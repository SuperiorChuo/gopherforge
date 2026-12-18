package ai

import (
	"strings"
	"unicode"
	"unicode/utf8"
)

// Enterprise + general Chinese lexicon for zero-CGO forward/backward maximum
// matching segmentation (Decision D2: application-layer Chinese segmentation
// feeding PostgreSQL simple tsvector & lexical BM25 without rebuilding PG image).
var zhSegmentLexicon = map[string]struct{}{
	// Common enterprise, SaaS, ops, HR, finance, engineering terms
	"知识库": {}, "向量检索": {}, "混合检索": {}, "全文检索": {}, "关键词": {}, "语义检索": {},
	"重排": {}, "重排序": {}, "上下文": {}, "提示词": {}, "大模型": {}, "智能体": {}, "工作流": {},
	"审批流": {}, "人工审批": {}, "审批": {}, "驳回": {}, "通过": {}, "权限": {}, "角色": {},
	"租户": {}, "多租户": {}, "数据隔离": {}, "配额": {}, "限流": {}, "熔断": {}, "降级": {},
	"网关": {}, "超时": {}, "重试": {}, "负载均衡": {}, "故障排查": {}, "排障": {}, "回滚": {},
	"灰度": {}, "灰度发布": {}, "蓝绿发布": {}, "生产环境": {}, "预发环境": {}, "测试环境": {},
	"数据库": {}, "主从延迟": {}, "连接池": {}, "索引": {}, "迁移": {}, "备份": {}, "恢复": {},
	"容器": {}, "集群": {}, "节点": {}, "监控": {}, "告警": {}, "报警": {}, "日志": {}, "链路追踪": {},
	"登录": {}, "认证": {}, "鉴权": {}, "单点登录": {}, "令牌": {}, "密钥": {}, "加密": {}, "安全": {},
	"漏洞": {}, "防注入": {}, "白名单": {}, "黑名单": {}, "审计": {}, "审计日志": {}, "合规": {},
	"退款": {}, "退款申请": {}, "退款流程": {}, "退款规范": {}, "报销": {}, "报销流程": {}, "发票": {},
	"采购": {}, "合同": {}, "订单": {}, "账单": {}, "结算": {}, "财务": {}, "预算": {}, "成本": {},
	"员工": {}, "入职": {}, "离职": {}, "年假": {}, "病假": {}, "请假": {}, "考勤": {}, "加班": {},
	"薪酬": {}, "绩效": {}, "福利": {}, "制度": {}, "规范": {}, "手册": {}, "操作手册": {}, "应急预案": {},
	"客户": {}, "客服": {}, "工单": {}, "坐席": {}, "知识": {}, "文档": {}, "切片": {}, "分块": {},
	"嵌入": {}, "模型": {}, "接口": {}, "配置": {}, "参数": {}, "错误码": {}, "异常": {}, "性能": {},
	"优化": {}, "延迟": {}, "吞吐": {}, "内存": {}, "磁盘": {}, "网络": {}, "域名": {}, "证书": {},
	"工作日": {}, "原路退回": {}, "三甲医院": {}, "证明": {}, "编号": {}, "申请人": {}, "管理员": {},
	"系统": {}, "平台": {}, "服务": {}, "微服务": {}, "前端": {}, "后端": {}, "移动端": {}, "小程序": {},
	"通知": {}, "消息": {}, "邮件": {}, "短信": {}, "站内信": {}, "回调": {}, "触发器": {}, "定时任务": {},
	"评测": {}, "召回率": {}, "准确率": {}, "忠实度": {}, "引用": {}, "来源": {}, "摘要": {}, "标题": {},
	"章节": {}, "表格": {}, "代码": {}, "附件": {}, "图片": {}, "识别": {}, "解析": {}, "同步": {},
	"增量": {}, "增量同步": {}, "全量": {}, "重建": {}, "索引重建": {}, "状态": {}, "失败": {}, "成功": {},
}

const maxZhWordRunes = 6

// SegmentForFTS converts mixed Chinese/English text into a space-delimited
// token string suitable for PostgreSQL `to_tsvector('simple', ...)` and
// SQLite/Go lexical scoring. It applies dictionary-based forward maximum
// matching for Chinese runs PLUS overlapping bigrams for OOV compound terms.
func SegmentForFTS(text string) string {
	tokens := SegmentTokens(text, 512)
	return strings.Join(tokens, " ")
}

// SegmentTokens extracts normalized lowercase English/identifier words and
// segmented Chinese words + OOV bigrams, capped at maxTokens unique-preserving
// terms (retaining duplicates up to 3x for TF weighting when maxTokens > 0).
func SegmentTokens(text string, maxTokens int) []string {
	text = strings.TrimSpace(text)
	if text == "" {
		return nil
	}
	var out []string
	var asciiBuf strings.Builder
	var hanBuf []rune
	freq := make(map[string]int)

	emit := func(tok string) {
		tok = strings.TrimSpace(strings.ToLower(tok))
		if tok == "" {
			return
		}
		if maxTokens > 0 && len(out) >= maxTokens {
			return
		}
		if freq[tok] >= 3 {
			return
		}
		freq[tok]++
		out = append(out, tok)
	}

	flushASCII := func() {
		if asciiBuf.Len() == 0 {
			return
		}
		raw := strings.Trim(strings.ToLower(asciiBuf.String()), "-_./")
		asciiBuf.Reset()
		if utf8.RuneCountInString(raw) >= 2 {
			emit(raw)
			// Also emit sub-parts for snake_case / kebab-case / dot.path identifiers.
			if strings.ContainsAny(raw, "_-./") {
				for _, part := range strings.FieldsFunc(raw, func(r rune) bool {
					return r == '_' || r == '-' || r == '.' || r == '/'
				}) {
					if utf8.RuneCountInString(part) >= 2 && part != raw {
						emit(part)
					}
				}
			}
		}
	}

	flushHan := func() {
		if len(hanBuf) == 0 {
			return
		}
		n := len(hanBuf)
		i := 0
		for i < n {
			matched := false
			maxL := maxZhWordRunes
			if n-i < maxL {
				maxL = n - i
			}
			for l := maxL; l >= 2; l-- {
				cand := string(hanBuf[i : i+l])
				if _, ok := zhSegmentLexicon[cand]; ok {
					emit(cand)
					// Also emit internal bigrams for long 4+ rune lexicon terms so partial queries hit.
					if l >= 4 {
						for k := 0; k+2 <= l; k += 2 {
							emit(string(hanBuf[i+k : i+k+2]))
						}
					}
					i += l
					matched = true
					break
				}
			}
			if !matched {
				if i+1 < n {
					emit(string(hanBuf[i : i+2]))
				} else if n == 1 {
					emit(string(hanBuf[i : i+1]))
				}
				i++
			}
		}
		hanBuf = hanBuf[:0]
	}

	for _, r := range text {
		switch {
		case unicode.Is(unicode.Han, r):
			flushASCII()
			hanBuf = append(hanBuf, r)
		case (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') || r == '_' || r == '-' || r == '.' || r == '/':
			flushHan()
			asciiBuf.WriteRune(r)
		default:
			flushASCII()
			flushHan()
		}
	}
	flushASCII()
	flushHan()
	return out
}
