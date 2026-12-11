package api

import (
	"github.com/gin-gonic/gin"
	sharedaudit "github.com/go-admin-kit/services/shared/pkg/audittrail"
	"github.com/go-admin-kit/services/shared/pkg/gatewayauth"
)

// RegisterRoutes mounts all cc-service HTTP routes onto r.
func (s *Server) RegisterRoutes(r *gin.Engine) {
	// health (no auth)
	r.GET("/api/v1/health/live", s.HealthLive)
	r.GET("/api/v1/health/ready", s.HealthReady)
	r.GET("/api/v1/cc/health/live", s.HealthLive)
	r.GET("/api/v1/cc/health/ready", s.HealthReady)

	// webhook：freeswitch-cc control-api 推送，HMAC 验签（不走网关 ForwardAuth）
	r.POST("/api/v1/cc/webhook", s.Webhook)
	// mod_json_cdr 话单直投（Basic 认证，不走网关 ForwardAuth）
	r.POST("/api/v1/cc/cdr", s.ReceiveCDR)
	// 来显归属：mod_cidlookup 直连反查（Basic/Token 认证，裸文本客户名/404）
	r.GET("/api/v1/cc/cid", s.CidLookup)
	// 实时事件 WS（坐席浏览器弹屏底座）：经 POST /api/v1/cc/ws/ticket 换取 60 秒一次性票据。
	r.GET("/api/v1/cc/ws", s.WebSocket)
	r.POST("/api/v1/cc/ws/ticket", gatewayauth.RequireAnyPermission("cc:read", "cc:write"), s.CreateWebSocketTicket)
	// 内部：notify → 语音通知入队（X-Internal-Token，内网直连，不走网关）
	r.POST("/api/v1/cc/internal/voice-notify", s.InternalVoiceNotify)
	r.POST("/api/v1/cc/internal/risk-check", s.InternalRiskCheck)
	r.POST("/api/v1/cc/internal/early-media/classify", s.InternalEarlyMediaClassify)

	// admin（网关 X-Auth-* 头优先，Bearer JWT 兜底）
	admin := r.Group("", gatewayauth.RequireReadWritePermissions("cc:read", "cc:write"), sharedaudit.AuditHeaderMiddleware())
	admin.GET("/api/v1/cc/calls", s.ListCalls)
	admin.PUT("/api/v1/cc/calls/:call_id/wrap-up", s.SaveCallWrapUp)
	admin.POST("/api/v1/cc/agents/status-log", s.RecordAgentStatusLog)
	// 号码识客聚合（坐席工作台来电弹屏）
	admin.GET("/api/v1/cc/lookup", s.Lookup)
	admin.GET("/api/v1/cc/agents", s.ListAgents)
	admin.GET("/api/v1/cc/webphone/config", s.WebPhoneConfig)
	admin.PUT("/api/v1/cc/agents/:user_id", s.BindAgent)
	admin.DELETE("/api/v1/cc/agents/:user_id", s.UnbindAgent)
	// 来显归属：联系人库维护（话单页"备注姓名"）
	admin.GET("/api/v1/cc/contacts", s.ListContacts)
	admin.POST("/api/v1/cc/contacts", s.UpsertContact)
	admin.DELETE("/api/v1/cc/contacts/:number", s.DeleteContact)
	// 呼叫报表（纯 cc_calls 聚合）
	admin.GET("/api/v1/cc/reports/overview", s.ReportsOverview)
	admin.GET("/api/v1/cc/fs/status", s.FSStatus)
	admin.POST("/api/v1/cc/fs/webhook-test", s.WebhookTest)
	// 呼叫控制（fscontrol.go）
	admin.GET("/api/v1/cc/fs/registrations", s.FSRegistrations)
	admin.GET("/api/v1/cc/fs/channels", s.FSChannels)
	admin.POST("/api/v1/cc/fs/originate", s.FSOriginate)
	admin.POST("/api/v1/cc/fs/hangup", s.FSHangup)
	// 坐席通话操控（fscontrol.go）：转移/保持/停泊/DTMF
	admin.POST("/api/v1/cc/fs/transfer", s.FSTransfer)
	admin.POST("/api/v1/cc/fs/hold", s.FSHold)
	admin.POST("/api/v1/cc/fs/park", s.FSPark)
	admin.POST("/api/v1/cc/fs/dtmf", s.FSDTMF)
	admin.GET("/api/v1/cc/fs/parked", s.FSParked)
	// 分机管理 + 录音（fscontrol.go）
	admin.GET("/api/v1/cc/fs/extensions", s.FSExtensions)
	admin.POST("/api/v1/cc/fs/extensions", s.FSCreateExtension)
	admin.PUT("/api/v1/cc/fs/extensions/:ext", s.FSEditExtension)
	admin.DELETE("/api/v1/cc/fs/extensions/:ext", s.FSDeleteExtension)
	admin.GET("/api/v1/cc/fs/recordings", s.FSRecordings)
	admin.GET("/api/v1/cc/fs/recordings/:file", s.FSRecordingFile)
	// 语音信箱留言（fscontrol.go）
	admin.GET("/api/v1/cc/fs/voicemails", s.FSVoicemails)
	admin.GET("/api/v1/cc/fs/voicemails/:ext/:file", s.FSVoicemailFile)
	admin.DELETE("/api/v1/cc/fs/voicemails/:ext/:file", s.FSVoicemailDelete)
	// SIP 线路 + IVR（fscontrol.go）
	admin.GET("/api/v1/cc/fs/gateways", s.FSGateways)
	admin.POST("/api/v1/cc/fs/gateways", s.FSCreateGateway)
	admin.PUT("/api/v1/cc/fs/gateways/:name", s.FSUpdateGateway)
	admin.DELETE("/api/v1/cc/fs/gateways/:name", s.FSDeleteGateway)
	// LCR 选路预览（纯内存计算，代理 control-api）
	admin.GET("/api/v1/cc/fs/lcr-preview", s.FSLCRPreview)
	admin.GET("/api/v1/cc/fs/ivrs", s.FSIVRs)
	admin.POST("/api/v1/cc/fs/ivrs", s.FSCreateIVR)
	admin.PUT("/api/v1/cc/fs/ivrs/:name", s.FSUpdateIVR)
	admin.DELETE("/api/v1/cc/fs/ivrs/:name", s.FSDeleteIVR)
	// 队列 + 坐席（fsqueues.go）
	admin.GET("/api/v1/cc/fs/queues", s.FSCCQueues)
	admin.POST("/api/v1/cc/fs/queues", s.FSCreateCCQueue)
	admin.PUT("/api/v1/cc/fs/queues/:name", s.FSUpdateCCQueue)
	admin.DELETE("/api/v1/cc/fs/queues/:name", s.FSDeleteCCQueue)
	admin.PUT("/api/v1/cc/fs/queues/:name/agents", s.FSUpsertQueueAgent)
	admin.DELETE("/api/v1/cc/fs/queues/:name/agents/:ext", s.FSRemoveQueueAgent)
	admin.POST("/api/v1/cc/fs/agent-status", s.FSSetAgentStatus)
	// 营业时间路由（fstimeroutes.go）
	admin.GET("/api/v1/cc/fs/time-routes", s.FSTimeRoutes)
	admin.POST("/api/v1/cc/fs/time-routes", s.FSCreateTimeRoute)
	admin.PUT("/api/v1/cc/fs/time-routes/:name", s.FSUpdateTimeRoute)
	admin.DELETE("/api/v1/cc/fs/time-routes/:name", s.FSDeleteTimeRoute)
	// 响铃组（fstimeroutes.go）
	admin.GET("/api/v1/cc/fs/ring-groups", s.FSRingGroups)
	admin.POST("/api/v1/cc/fs/ring-groups", s.FSCreateRingGroup)
	admin.PUT("/api/v1/cc/fs/ring-groups/:name", s.FSUpdateRingGroup)
	admin.DELETE("/api/v1/cc/fs/ring-groups/:name", s.FSDeleteRingGroup)
	// 班长话务监控台聚合
	admin.GET("/api/v1/cc/fs/monitor", s.FSMonitor)
	// 会议室（fsconferences.go）
	admin.GET("/api/v1/cc/fs/conferences", s.FSConferences)
	admin.POST("/api/v1/cc/fs/conferences", s.FSCreateConference)
	admin.PUT("/api/v1/cc/fs/conferences/:name", s.FSUpdateConference)
	admin.DELETE("/api/v1/cc/fs/conferences/:name", s.FSDeleteConference)
	admin.POST("/api/v1/cc/fs/conferences/:name/action", s.FSConferenceAction)
	// 质检（监听/耳语/强插 + 通话中录音）
	admin.POST("/api/v1/cc/fs/supervise", s.FSSupervise)
	admin.POST("/api/v1/cc/fs/uuid-record", s.FSUUIDRecord)
	// 排队音乐
	admin.GET("/api/v1/cc/fs/moh", s.FSMOHList)
	admin.POST("/api/v1/cc/fs/moh", s.FSMOHUpload)
	admin.GET("/api/v1/cc/fs/moh/:file", s.FSMOHFile)
	admin.DELETE("/api/v1/cc/fs/moh/:file", s.FSMOHDelete)
	// 提示音库（上传 + TTS 预生成）
	admin.GET("/api/v1/cc/fs/prompts", s.FSPromptsList)
	admin.POST("/api/v1/cc/fs/prompts", s.FSPromptUpload)
	admin.POST("/api/v1/cc/fs/prompts/tts", s.FSPromptTTS)
	admin.GET("/api/v1/cc/fs/prompts/:file", s.FSPromptFile)
	admin.DELETE("/api/v1/cc/fs/prompts/:file", s.FSPromptDelete)
	// 黑名单
	admin.GET("/api/v1/cc/fs/blacklist", s.FSBlacklist)
	admin.POST("/api/v1/cc/fs/blacklist", s.FSBlacklistAdd)
	admin.DELETE("/api/v1/cc/fs/blacklist/:number", s.FSBlacklistRemove)
	// 计费管理（billing.go）：费率 / 账户余额 / 话费流水 / 资金流水
	admin.GET("/api/v1/cc/billing/rates", s.ListRates)
	admin.POST("/api/v1/cc/billing/rates", s.UpsertRate)
	admin.DELETE("/api/v1/cc/billing/rates/:id", s.DeleteRate)
	admin.GET("/api/v1/cc/billing/account", s.GetAccount)
	admin.POST("/api/v1/cc/billing/recharge", s.Recharge)
	admin.GET("/api/v1/cc/billing/charges", s.ListCharges)
	admin.GET("/api/v1/cc/billing/txns", s.ListAccountTxns)
	// 月账单（billing_admin.go）：平台看全部、租户看自己；导出 CSV 明细
	admin.GET("/api/v1/cc/billing/bills", s.ListBills)
	admin.GET("/api/v1/cc/billing/bills/:id/export", s.ExportBillCSV)
	// 平台侧账务（billing_admin.go，仅 tenant=1）：总览 / 代充值 / 冻结 / 出账
	admin.GET("/api/v1/cc/billing/admin/overview", s.AdminAccountsOverview)
	admin.POST("/api/v1/cc/billing/admin/recharge", s.AdminRecharge)
	admin.POST("/api/v1/cc/billing/admin/status", s.AdminSetStatus)
	admin.GET("/api/v1/cc/billing/admin/txns", s.AdminListTxns)
	admin.POST("/api/v1/cc/billing/admin/bills/generate", s.AdminGenerateBills)
	// 录音转写质检（qc.go）：转写入队（202 + job id）、任务查询、单查、结果列表、
	// 关键词库 CRUD。转写实际执行在后台 worker（qc_worker.go）。
	admin.POST("/api/v1/cc/qc/transcribe", s.QcTranscribe)
	admin.GET("/api/v1/cc/qc/transcribe/jobs", s.QcTranscribeJobByCall)
	admin.GET("/api/v1/cc/qc/transcribe/jobs/:id", s.QcTranscribeJob)
	admin.GET("/api/v1/cc/qc/transcripts", s.QcTranscript)
	admin.GET("/api/v1/cc/qc/results", s.QcResults)
	admin.POST("/api/v1/cc/qc/results/:call_id/re-evaluate", s.QcReEvaluate)
	admin.POST("/api/v1/cc/qc/results/:call_id/review", s.QcReview)
	admin.POST("/api/v1/cc/qc/results/:call_id/appeal", s.QcAppeal)
	admin.GET("/api/v1/cc/qc/keywords", s.QcKeywords)
	admin.POST("/api/v1/cc/qc/keywords", s.QcCreateKeyword)
	admin.DELETE("/api/v1/cc/qc/keywords/:id", s.QcDeleteKeyword)
	// 外呼任务批次与名单拨号池（upgrade.go）
	admin.GET("/api/v1/cc/campaigns", s.ListCampaigns)
	admin.POST("/api/v1/cc/campaigns", s.CreateCampaign)
	admin.PUT("/api/v1/cc/campaigns/:id", s.UpdateCampaign)
	admin.DELETE("/api/v1/cc/campaigns/:id", s.DeleteCampaign)
	admin.GET("/api/v1/cc/campaigns/:id/leads", s.ListCampaignLeads)
	admin.POST("/api/v1/cc/campaigns/:id/leads/import", s.ImportCampaignLeads)
	admin.POST("/api/v1/cc/campaigns/:id/next-lead", s.ClaimNextCampaignLead)
	admin.POST("/api/v1/cc/campaigns/:id/leads/:lead_id/outcome", s.RecordCampaignLeadOutcome)
	// 外呼风控（risk.go）：租户策略 + 黑白名单；originate 路径强制执行
	admin.GET("/api/v1/cc/risk/policy", s.GetRiskPolicy)
	admin.PUT("/api/v1/cc/risk/policy", s.SaveRiskPolicy)
	admin.GET("/api/v1/cc/risk/lists", s.ListRiskLists)
	admin.POST("/api/v1/cc/risk/lists", s.CreateRiskList)
	admin.DELETE("/api/v1/cc/risk/lists/:id", s.DeleteRiskList)
	admin.GET("/api/v1/cc/voice", s.ListVoiceNotifies)
	admin.POST("/api/v1/cc/voice", s.CreateVoiceNotify)
}
