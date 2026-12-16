---
title: "Excel Import/Export"
description: "Guide to Excel and CSV import/export in GopherForge: shared/pkg/excel streaming writer, user bulk import with partial-success semantics, domain CSV exports, formula-injection protection, and developer recipe."
---

# Excel Import/Export

GopherForge ships unified import/export primitives across backend and frontend: the shared **`shared/pkg/excel`** Go package (bounded-memory `excelize/v2` `StreamWriter`), the reusable **`ExcelImportModal`** React dialog, and the UTF-8 BOM **`exportCsv.ts`** helper—covering bidirectional user `.xlsx` workflows plus bounded CSV exports across operational domains.

## Architecture & Data Flow

```text
  ┌──────────────────────── Export Pipeline ────────────────────────┐
  │  Active list filters + Auth + RBAC Permission + DataScope       │
  │                         │                                       │
  │   XLSX (shared/pkg/excel StreamWriter · paged streaming fetch)  │
  │   CSV  (UTF-8 BOM · formula-injection guard · bounded row cap)  │
  └─────────────────────────┬───────────────────────────────────────┘
                            ▼
             Browser Attachment Download (RFC 5987 Content-Disposition)

  ┌──────────────────────── Import Pipeline ────────────────────────┐
  │  1. GET  /import-template → sample .xlsx with instructions row  │
  │  2. POST /import (multipart `file` ≤ 5 MB)                      │
  │     · excel.ReadFirstSheet(r, maxRows) errors on overflow       │
  │     · Per-row validation: header / dept scope / quota / dupes   │
  │     · Partial-success response: { total, success, failed, errors}│
  └─────────────────────────┬───────────────────────────────────────┘
                            ▼
           ExcelImportModal renders summary + per-row error table
```

| Building Block | Path | Role |
|----------------|------|------|
| Go XLSX Helper | `microservices/services/shared/pkg/excel/excel.go` | `NewSheet` / `AppendRow` / `WriteHTTP` (streaming) and `ReadFirstSheet` / `Cell` (bounded reads) |
| User Import/Export | `microservices/services/identity/internal/api/system/user_excel.go` | Reference bidirectional implementation enforcing permissions, data scope, and tenant quotas |
| React Import Modal | `microservices/web/src/components/common/ExcelImportModal.tsx` | Template download, `.xlsx` drag-and-drop upload, summary banner, and per-row error table |
| Client CSV Helper | `microservices/web/src/utils/exportCsv.ts` | `downloadCsv` with UTF-8 BOM and spreadsheet formula-injection escaping |

## Platform Import/Export Matrix

| Domain | Owning Service | Endpoint | Format & Cap | Permissions & Guards |
|--------|----------------|----------|--------------|----------------------|
| User Export | `identity-service` | `GET /api/v1/users/export` | `.xlsx` (paged streaming, `10,000`-row cap with explicit truncation row) | `system:user:list` + `DataScope` |
| User Import Template | `identity-service` | `GET /api/v1/users/import-template` | `.xlsx` (sample row + instructions) | `system:user:create` |
| Bulk User Import | `identity-service` | `POST /api/v1/users/import` | `.xlsx` (≤ `5 MB`, capped by `UserImportMaxRows`) | `system:user:create` + `DataScope.AllowsDepartment` + tenant user quota |
| Ticket Export | `ticket-service` | `GET /api/v1/ticket/export` | `.csv` (server-side filtered, bounded rows) | `ticket:read` + tenant isolation |
| IM Ops Stats | `im-service` | `GET /api/v1/im/agent/stats/export` | `.csv` (UTF-8 BOM) | `im:agent:access` or `im:admin:manage` |
| CC Monthly Bill | `cc-service` | `GET /api/v1/cc/billing/bills/:id/export` | `.csv` (`csvSafe` formula-injection guard) | `cc:read` + tenant isolation |
| Login/Op/Audit Logs | `audit-service` | `GET /api/v1/{login-logs,operation-logs,logs/audit}/export` | `.csv` (audit logs also support compliance JSON stream) | `system:log:{login,operation,audit}` + data scope |

## Core Mechanisms

### 1. Template Generation & Partial-Success Bulk Import

Bulk user import (`POST /api/v1/users/import`) enforces every creation invariant without backdoors:

- **Template Columns**: `Username*`, `Nickname`, `Initial Password` (falls back to default if blank; ≥ 6 chars when provided), `Email`, `Phone`, `Department Name` (must exist and be unique within the tenant), and `Status` (enabled/disabled).
- **Header & Blank-Row Tolerance**: Blank lines and template instruction rows are silently skipped; mismatched header sheets are rejected upfront.
- **Partial-Success Semantics**: A failing row (missing username, duplicate username, ambiguous or missing department, out-of-scope department, or exceeded tenant quota) never aborts valid rows. Results return sorted by Excel row number:

```json
{
  "total": 50,
  "success": 48,
  "failed": 2,
  "errors": [
    { "row": 7, "username": "lisi", "reason": "Department does not exist" },
    { "row": 19, "username": "wangwu", "reason": "No permission to import into this department" }
  ]
}
```

### 2. Bounded-Memory Streaming Export & Explicit Truncation

- `shared/pkg/excel` streams rows via `excelize.StreamWriter` fed by paged database callbacks (`StreamExportUsersContext`), keeping only a single page in RAM instead of materializing 10,000 structs at once.
- When an export hits its cap (e.g. `10,000` users), it appends an explicit truncation notice row rather than silently dropping records.
- On import, `excel.ReadFirstSheet(r, maxRows)` (default `2000` rows) rejects oversized files (`> maxRows + 1` including header) instead of silently truncating or exhausting memory.

### 3. Formula Injection (CSV Injection) Protection

User-supplied values starting with `=`, `+`, `-`, `@`, `\t`, or `\r` can execute as spreadsheet formulas when opened in Excel. GopherForge mitigates this on both ends:

- **Frontend (`exportCsv.ts`)**: `escapeCsvCell` prefixes leading `/^[=+\-@\t\r]/` cells with a single quote `'`, applies RFC 4180 quoting, and prepends `\uFEFF` UTF-8 BOM for clean CJK rendering.
- **Backend CSV Writers (e.g. `cc-service` `csvSafe`)**: Similarly neutralize leading `=+-@` characters and strip delimiter/control characters from externally sourced strings.

## Developer Recipe: Adding Import/Export to a New Resource

### Backend (approx. 30 lines)

```go
import "github.com/go-admin-kit/services/shared/pkg/excel"

func (a *OrderAPI) ExportOrders(c *gin.Context) {
    // 1. Bind the same list filters + authz.ResolveUserDataScopeFromContext(c)
    sheet, err := excel.NewSheet("Orders", []string{"ID", "Customer", "Amount"}, []float64{10, 24, 14})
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
        _ = sheet.AppendRow("...Export cap reached; narrow filters and export in batches")
    }
    _ = sheet.WriteHTTP(c.Writer, "orders.xlsx")
}
```

### Frontend (`ExcelImportModal`)

```tsx
<ExcelImportModal
  open={importOpen}
  title="Bulk Import Orders"
  hint="Download the template first (max 2,000 rows, ≤ 5 MB)"
  onClose={() => setImportOpen(false)}
  onDone={reloadTable}
  downloadTemplate={downloadOrderImportTemplate}
  doImport={importOrdersExcel}
/>
```

::: tip Implementation Checklist
- **Mirror list permissions and data scope on export**: Users must only export records they are authorized to list.
- **Reuse domain create validation on import**: Never insert directly into the table; invoke the service create path so tenant quotas, uniqueness checks, department boundaries, and audit logs remain intact. Perform all pre-flight checks before calling `WriteHTTP`, since JSON error envelopes cannot be written once streaming headers flush.
:::
