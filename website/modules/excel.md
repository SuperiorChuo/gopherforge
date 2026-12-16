---
title: "Excel 导入导出"
description: "GopherForge Excel 与 CSV 导入导出指南：shared/pkg/excel 流式写入、用户批量导入模板与部分成功语义、全域 CSV 导出清单、公式注入防护与业务模块复用配方。"
---

# Excel 导入导出

GopherForge 为后台列表导出与模板化批量导入提供统一基础设施：后端共享包 **`shared/pkg/excel`**（基于 `excelize/v2` `StreamWriter` 流式写出、内存有界）、前端通用上传弹窗 **`ExcelImportModal`** 与 UTF-8 BOM 客户端工具 **`exportCsv.ts`**，同时覆盖用户 XLSX 双向流转与多业务域 CSV 合规导出。

## 架构与数据流

```text
  ┌──────────────────────── 导出链路 ────────────────────────┐
  │  列表当前筛选条件 + Auth + RBAC 权限 + DataScope 数据范围 │
  │                       │                                  │
  │   XLSX (shared/pkg/excel StreamWriter · 分页流式拉取)     │
  │   CSV  (UTF-8 BOM · 公式注入转义 · 有界上限防 OOM)        │
  └───────────────────────┬──────────────────────────────────┘
                          ▼
             浏览器附件下载 (RFC 5987 Content-Disposition)

  ┌──────────────────────── 导入链路 ────────────────────────┐
  │  1. GET  /import-template → 带示例行与说明行的 .xlsx      │
  │  2. POST /import (multipart `file` ≤ 5MB)                │
  │     · excel.ReadFirstSheet(r, maxRows) 超行直接报错       │
  │     · 逐行校验：表头 / 必填 / 部门范围 / 租户配额 / 重名   │
  │     · 部分成功语义：返回 { total, success, failed, errors }│
  └───────────────────────┬──────────────────────────────────┘
                          ▼
           ExcelImportModal 渲染汇总与逐行错误定位表
```

| 组件 | 路径 | 职责 |
|------|------|------|
| 后端 XLSX 封装 | `microservices/services/shared/pkg/excel/excel.go` | `NewSheet` / `AppendRow` / `WriteHTTP`（流式写入）与 `ReadFirstSheet` / `Cell`（有界读取） |
| 用户导入导出实现 | `microservices/services/identity/internal/api/system/user_excel.go` | 首个完整双向接入点：导出 + 模板下载 + 批量导入（复用权限、数据范围与配额校验） |
| 前端导入弹窗 | `microservices/web/src/components/common/ExcelImportModal.tsx` | 模板下载、`.xlsx` 拖拽上传、部分成功汇总与逐行错误表格 |
| 前端 CSV 工具 | `microservices/web/src/utils/exportCsv.ts` | `downloadCsv`：带 UTF-8 BOM 与电子表格公式注入转义 |

## 全平台导入导出能力矩阵

| 业务域 | 所属服务 | 端点 | 格式与上限 | 权限与安全约束 |
|--------|----------|------|------------|----------------|
| 用户导出 | `identity-service` | `GET /api/v1/users/export` | `.xlsx`（流式分页，上限 `10,000` 行，超限末行明示截断） | `system:user:list` + `DataScope` 数据范围 |
| 用户导入模板 | `identity-service` | `GET /api/v1/users/import-template` | `.xlsx`（含示例行与填写说明） | `system:user:create` |
| 用户批量导入 | `identity-service` | `POST /api/v1/users/import` | `.xlsx`（文件 ≤ `5 MB`，受 `UserImportMaxRows` 限制） | `system:user:create` + `DataScope.AllowsDepartment` + 租户用户配额 |
| 工单导出 | `ticket-service` | `GET /api/v1/ticket/export` | `.csv`（服务端按筛选条件有界导出） | `ticket:read` + 租户隔离 |
| IM 运营统计 | `im-service` | `GET /api/v1/im/agent/stats/export` | `.csv`（带 UTF-8 BOM） | `im:agent:access` 或 `im:admin:manage` |
| 呼叫中心月账单 | `cc-service` | `GET /api/v1/cc/billing/bills/:id/export` | `.csv`（带 `csvSafe` 公式注入防护） | `cc:read` + 租户隔离 |
| 登录/操作/审计日志 | `audit-service` | `GET /api/v1/{login-logs,operation-logs,logs/audit}/export` | `.csv`（审计日志另支持合规 JSON 流） | `system:log:{login,operation,audit}` + 数据范围 |

## 核心机制详解

### 1. 模板生成与部分成功批量导入

用户批量导入（`POST /api/v1/users/import`）遵循严格的生产级防呆与零后门原则：

- **模板列契约**：`用户名*`、`昵称`、`初始密码`（留空使用系统默认密码，手填需 ≥ 6 位）、`邮箱`、`手机号`、`部门名称`（须为当前租户内已存在且唯一命名的部门）、`状态`（`启用` / `禁用` / `1` / `0`，默认启用）。
- **容错与表头校验**：自动跳过整行空白与以 `说明：` 开头的模板提示行；首列不含 `用户名` 直接拒绝，防止误传无关表格。
- **部分成功语义**：单行校验失败（用户名缺失、重名、租户同名部门歧义、无权操作目标部门、超出租户套餐人数配额等）不会中断其余有效行，服务端按 Excel 实际行号排序返回完整错误清单：

```json
{
  "total": 50,
  "success": 48,
  "failed": 2,
  "errors": [
    { "row": 7, "username": "lisi", "reason": "部门「不存在的部门」不存在" },
    { "row": 19, "username": "wangwu", "reason": "无权限在该部门下导入用户" }
  ]
}
```

### 2. 有界内存流式导出与显式截断

- `shared/pkg/excel` 内部使用 `excelize.StreamWriter` 逐行写出 XML 流，结合 `StreamExportUsersContext` 分页回调拉取数据，内存中仅驻留单页记录，避免一次性装载万行对象引发 OOM。
- 导出达到上限（如用户 `10,000` 行）时，不在静默中丢弃数据，而是在工作表末尾追加显式截断提示行，引导操作者缩小筛选范围分批导出。
- 导入侧 `excel.ReadFirstSheet(r, maxRows)`（默认上限 `2000` 行）在超过 `maxRows + 1`（含表头）时直接报错拒绝解析，防御恶意大表格内存放大攻击。

### 3. 电子表格公式注入（CSV Injection）防护

当导出内容包含用户输入（工单标题、来电备注、昵称、呼叫号码等）且被 Excel 打开时，以 `=`、`+`、`−`、`@`、`\t` 或 `\r` 开头的单元格可能被解释为公式执行。GopherForge 在导出侧执行统一转义：

- **前端工具（`exportCsv.ts`）**：`escapeCsvCell` 检测正则 `/^[=+\-@\t\r]/`，命中即前置单引号 `'`，同时按 RFC 4180 转义双引号/换行符，并写入 `\uFEFF` UTF-8 BOM 确保 Excel 打开中文无乱码。
- **后端 CSV 导出（如 `cc-service` `csvSafe`）**：对外部来源字段同样前置单引号拦截 `=+-@` 前缀并清除控制符。

## 二次开发：为新业务接入导入导出

### 后端接入（约 30 行）

```go
import "github.com/go-admin-kit/services/shared/pkg/excel"

func (a *OrderAPI) ExportOrders(c *gin.Context) {
    // 1. 解析列表同款筛选条件 + authz.ResolveUserDataScopeFromContext(c)
    sheet, err := excel.NewSheet("订单", []string{"ID", "客户", "金额(元)"}, []float64{10, 24, 14})
    if err != nil {
        response.InternalServerError(c, "failed to build excel")
        return
    }
    truncated, err := a.orderSvc.StreamExport(c.Request.Context(), req, func(batch []Order) error {
        for _, o := range batch {
            if err := sheet.AppendRow(o.ID, o.Customer, float64(o.AmountCents)/100); err != nil {
                return err
            }
        }
        return nil
    })
    if err != nil {
        response.InternalServerError(c, "failed to export orders")
        return
    }
    if truncated {
        _ = sheet.AppendRow("…已达导出上限，请缩小筛选范围分批导出")
    }
    _ = sheet.WriteHTTP(c.Writer, "orders.xlsx")
}
```

### 前端复用 `ExcelImportModal`

```tsx
<ExcelImportModal
  open={importOpen}
  title="批量导入订单"
  hint="请先下载模板，单次最多 2000 行，文件不超过 5MB"
  onClose={() => setImportOpen(false)}
  onDone={reloadTable}
  downloadTemplate={downloadOrderImportTemplate}
  doImport={importOrdersExcel}
/>
```

::: tip 开发 checklist
- **导出必查权限与数据范围**：与列表接口复用相同权限码（如 `*:list`）和 `DataScope`，绝不能绕过列表可见性。
- **导入必走业务创建校验**：逐行调用领域 Service 创建入口，确保租户配额、唯一约束、部门边界与操作审计全部生效；同时注意响应头已写出后无法再返回 JSON 错误包，应在调用 `WriteHTTP` 前完成全部数据校验。
:::
