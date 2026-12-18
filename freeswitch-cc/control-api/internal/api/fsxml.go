package api

import (
	"crypto/subtle"
	"errors"
	"fmt"
	"net/http"
	"regexp"
	"strings"

	"github.com/SuperiorChuo/go-freeswitch-cc/control-api/internal/extdir"
	"github.com/SuperiorChuo/go-freeswitch-cc/control-api/internal/store"
	"github.com/gin-gonic/gin"
	"gorm.io/gorm"
)

// mod_xml_curl 无状态配置服务：FS 在 directory / configuration / dialplan 查询时
// 都会 application/x-www-form-urlencoded POST 到这里。命中即答对应段 XML，
// 未命中或数据库异常答 not found → FS 回退磁盘 XML（零回归双轨兜底）。
//
// 鉴权用 BasicAuth（凭据内嵌在 xml_curl gateway-url 里，不落 X-CC-Token 头）：
// 用户固定 "fs"，口令与 CC_API_TOKEN 同源。此路由挂在 token 鉴权组之外，
// 自带 BasicAuth，避免 FS 端再拼自定义头。

const fsXMLBasicUser = "fs"

// fsXMLNotFound 是 mod_xml_curl 的标准“未命中”应答，FS 收到后回退磁盘文件。
const fsXMLNotFound = `<document type="freeswitch/xml">
  <section name="result">
    <result status="not found"/>
  </section>
</document>
`

// ext/password 已由 API 层正则约束成安全字符集；label 再做一层 XML 转义兜底，
// 与 extdir 物化文件保持同样的转义策略。
var fsXMLEscaper = strings.NewReplacer(
	"&", "&amp;", "<", "&lt;", ">", "&gt;", `"`, "&quot;", "'", "&apos;",
)

// aiVoicebotDestRe matches Phase 4 AI Voicebot entry destinations (`ai_bot_<id>`),
// mirroring freeswitch/conf/dialplan/default/27_ai_voicebot.xml.
var aiVoicebotDestRe = regexp.MustCompile(`^ai_bot_(\d+)$`)

// sipDomainLabelRe enforces strict RFC-safe hostname/IPv4 labels for multi-tenant
// SIP domains passed via mod_xml_curl `domain` form param.
var sipDomainLabelRe = regexp.MustCompile(`^[A-Za-z0-9](?:[A-Za-z0-9-]{0,61}[A-Za-z0-9])?$`)

// fsXMLTenantLimitDialplan mirrors freeswitch/conf/dialplan/default/28_tenant_limit.xml
// inside dynamically served mod_xml_curl default-context dialplans.
const fsXMLTenantLimitDialplan = `      <extension name="cc_tenant_domain_from_sbc" continue="true">
        <condition field="${cc_tenant_domain}" expression="^$"/>
        <condition field="${sip_h_X-Tenant-Domain}" expression="^[A-Za-z0-9]([A-Za-z0-9.-]{0,251}[A-Za-z0-9])?$">
          <action application="set" data="cc_tenant_domain=${sip_h_X-Tenant-Domain}" inline="true"/>
        </condition>
      </extension>
      <extension name="cc_tenant_domain_default" continue="true">
        <condition field="${cc_tenant_domain}" expression="^$">
          <action application="set" data="cc_tenant_domain=${domain_name}" inline="true"/>
        </condition>
      </extension>
      <extension name="cc_tenant_id_default" continue="true">
        <condition field="${cc_tenant_id}" expression="^$">
          <action application="set" data="cc_tenant_id=default" inline="true"/>
        </condition>
      </extension>
      <extension name="cc_tenant_concurrency_limit" continue="true">
        <condition field="${cc_tenant_max_calls}" expression="^[1-9]\d*$">
          <action application="limit" data="hash cc_tenant_${cc_tenant_domain} ${cc_tenant_id} ${cc_tenant_max_calls} !USER_BUSY"/>
        </condition>
      </extension>
`

func (s *Server) fsXML(c *gin.Context) {
	// BasicAuth：口令与 CC_API_TOKEN 同源。生产缺口令时 fail closed（503）。
	if s.Cfg.APIToken == "" {
		if s.Cfg.ProductionMode() {
			c.String(http.StatusServiceUnavailable, "fs-xml disabled: CC_API_TOKEN is not configured")
			return
		}
	} else {
		user, pass, ok := c.Request.BasicAuth()
		if !ok ||
			subtle.ConstantTimeCompare([]byte(user), []byte(fsXMLBasicUser)) != 1 ||
			subtle.ConstantTimeCompare([]byte(pass), []byte(s.Cfg.APIToken)) != 1 {
			c.Header("WWW-Authenticate", `Basic realm="fs-xml"`)
			c.String(http.StatusUnauthorized, "unauthorized")
			return
		}
	}

	section := c.PostForm("section")
	switch section {
	case "directory":
		body, result := s.fsXMLDirectory(c)
		s.recordXMLCurlMetric("directory", result)
		s.fsXMLRespond(c, body)
	case "configuration":
		body, result := s.fsXMLConfiguration(c)
		s.recordXMLCurlMetric("configuration", result)
		s.fsXMLRespond(c, body)
	case "dialplan":
		body, result := s.fsXMLDialplan(c)
		s.recordXMLCurlMetric("dialplan", result)
		s.fsXMLRespond(c, body)
	default:
		s.recordXMLCurlMetric("other", "not_found")
		s.fsXMLRespond(c, fsXMLNotFound)
	}
}

func (s *Server) recordXMLCurlMetric(section, result string) {
	if s.Metrics != nil && s.Metrics.XMLCurlRequestsTotal != nil {
		s.Metrics.XMLCurlRequestsTotal.WithLabelValues(section, result).Inc()
	}
}

func (s *Server) fsXMLDirectory(c *gin.Context) (string, string) {
	user := c.PostForm("user")
	domain := c.PostForm("domain")
	if user == "" {
		return fsXMLNotFound, "not_found"
	}
	src := s.extLookup()
	if src == nil {
		return fsXMLNotFound, "not_found"
	}
	// 按 ext 查动态分机；domain 不匹配也容错（只按 ext，用 FS 送来的 domain 回填）。
	e, err := src.GetExtension(user)
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			// 动态库没有 → 让 FS 回退磁盘上的静态/已物化分机文件。
			return fsXMLNotFound, "not_found"
		}
		// 库异常也答 not found，避免 500 阻断注册/呼叫（磁盘文件仍可顶）。
		return fsXMLNotFound, "error"
	}
	return renderDirectoryXML(domain, *e), "hit"
}

func (s *Server) fsXMLConfiguration(c *gin.Context) (string, string) {
	keyValue := c.PostForm("key_value")
	src := s.xmlConfig()
	if src == nil {
		return fsXMLNotFound, "not_found"
	}

	switch keyValue {
	case "ivr.conf":
		menus, err := src.ListIVRMenus()
		if err != nil {
			return fsXMLNotFound, "error"
		}
		if len(menus) == 0 {
			return fsXMLNotFound, "not_found"
		}
		var b strings.Builder
		b.WriteString(`<document type="freeswitch/xml">
  <section name="configuration">
    <configuration name="ivr.conf" description="IVR menus">
      <menus>
`)
		rendered := 0
		for _, m := range menus {
			entries, perr := extdir.ParseIVREntries(m.Entries)
			if perr != nil {
				continue
			}
			b.WriteString(extdir.RenderIVRMenuFragment(m, entries))
			rendered++
		}
		if rendered == 0 {
			return fsXMLNotFound, "not_found"
		}
		b.WriteString(`      </menus>
    </configuration>
  </section>
</document>
`)
		return b.String(), "hit"

	case "callcenter.conf":
		queues, err := src.ListCCQueues()
		if err != nil {
			return fsXMLNotFound, "error"
		}
		agents, err := src.ListQueueAgents("")
		if err != nil {
			return fsXMLNotFound, "error"
		}
		if len(queues) == 0 && len(agents) == 0 {
			return fsXMLNotFound, "not_found"
		}
		return fmt.Sprintf(`<document type="freeswitch/xml">
  <section name="configuration">
    <configuration name="callcenter.conf" description="CallCenter">
      <settings/>
%s    </configuration>
  </section>
</document>
`, extdir.RenderCCQueuesInner(queues, agents)), "hit"

	case "sofia.conf":
		// Only serve external profile / named gateway lookups dynamically so
		// internal.xml (WSS/TLS/SIP) and full-boot disk sofia.conf are never shadowed.
		profile := c.PostForm("profile")
		gwName := c.PostForm("gateway")
		if profile != "external" && gwName == "" {
			return fsXMLNotFound, "not_found"
		}
		if profile != "" && profile != "external" {
			return fsXMLNotFound, "not_found"
		}
		gws, err := src.ListGateways()
		if err != nil {
			return fsXMLNotFound, "error"
		}
		var b strings.Builder
		matched := 0
		for _, g := range gws {
			if g.Disabled {
				continue
			}
			if gwName != "" && g.Name != gwName {
				continue
			}
			b.WriteString(extdir.RenderGatewayFragment(g))
			matched++
		}
		if matched == 0 {
			return fsXMLNotFound, "not_found"
		}
		return fmt.Sprintf(`<document type="freeswitch/xml">
  <section name="configuration">
    <configuration name="sofia.conf" description="sofia Endpoint">
      <profiles>
        <profile name="external">
          <gateways>
%s          </gateways>
        </profile>
      </profiles>
    </configuration>
  </section>
</document>
`, b.String()), "hit"

	default:
		return fsXMLNotFound, "not_found"
	}
}

func (s *Server) fsXMLDialplan(c *gin.Context) (string, string) {
	ctxName := c.PostForm("Caller-Context")
	// Static public (10_cc_inbound) and features contexts always fall back to disk XML.
	if ctxName != "" && ctxName != "default" {
		return fsXMLNotFound, "not_found"
	}
	dest := c.PostForm("Caller-Destination-Number")
	if dest == "" {
		return fsXMLNotFound, "not_found"
	}
	// Phase 4: route ^ai_bot_(\d+)$ consistently via mod_xml_curl (matching 27_ai_voicebot.xml).
	if aiVoicebotDestRe.MatchString(dest) {
		return renderAIVoicebotDialplanXML(), "hit"
	}
	src := s.xmlConfig()
	if src == nil {
		return fsXMLNotFound, "not_found"
	}

	var exts strings.Builder

	// 1. Time routes (prefix 15 — highest priority; may front a queue/IVR/ring-group).
	if routes, err := src.ListTimeRoutes(); err == nil {
		for _, tr := range routes {
			if tr.AccessNumber == dest {
				exts.WriteString(extdir.RenderTimeRouteExtensions(tr))
			}
		}
	}

	// 2. CallCenter queues (prefix 30).
	if queues, err := src.ListCCQueues(); err == nil {
		for _, q := range queues {
			if q.AccessNumber == dest {
				exts.WriteString(extdir.RenderQueueDialplanExtension(q))
			}
		}
	}

	// 3. IVR menus (prefix 40) and IVR collect hidden extensions (prefix 55).
	if menus, err := src.ListIVRMenus(); err == nil {
		isCollect := strings.HasPrefix(dest, "cccollect_")
		for _, m := range menus {
			if m.AccessNumber == dest {
				exts.WriteString(extdir.RenderIVRDialplanExtension(m))
			}
			if isCollect {
				entries, perr := extdir.ParseIVREntries(m.Entries)
				if perr != nil {
					continue
				}
				for _, e := range entries {
					if e.Action != "collect" {
						continue
					}
					if extdir.CollectDialplanExt(m.Name, e.Digits) != dest {
						continue
					}
					if p, ok := extdir.ParseCollect(e.Target); ok {
						exts.WriteString(extdir.RenderCollectDialplanExtension(m.Name, e, p))
					}
				}
			}
		}
	}

	// 4. Fixed conferences (prefix 40).
	if rooms, err := src.ListConferences(); err == nil {
		for _, room := range rooms {
			if room.Number == dest {
				exts.WriteString(extdir.RenderConferenceExtension(room))
			}
		}
	}

	// 5. Ring groups (prefix 45).
	if groups, err := src.ListRingGroups(); err == nil {
		for _, rg := range groups {
			if rg.AccessNumber == dest {
				exts.WriteString(extdir.RenderRingGroupExtension(rg))
			}
		}
	}

	// 6. Outbound LCR gateway groups with non-empty DialPrefix (prefix 20).
	if exts.Len() == 0 {
		if gws, err := src.ListGateways(); err == nil {
			if prefix, matched := extdir.MatchGatewayDialplanGroup(gws, dest); len(matched) > 0 {
				exts.WriteString(extdir.RenderGroupDialplanExtension(prefix, matched))
			}
		}
	}

	if exts.Len() == 0 {
		return fsXMLNotFound, "not_found"
	}

	return fmt.Sprintf(`<document type="freeswitch/xml">
  <section name="dialplan" description="Dynamic Dialplan">
    <context name="default">
%s%s    </context>
  </section>
</document>
`, fsXMLTenantLimitDialplan, exts.String()), "hit"
}

func (s *Server) fsXMLRespond(c *gin.Context, body string) {
	c.Header("Content-Type", "text/xml")
	c.String(http.StatusOK, body)
}

func renderAIVoicebotDialplanXML() string {
	return `<document type="freeswitch/xml">
  <section name="dialplan" description="Dynamic Dialplan">
    <context name="default">
` + fsXMLTenantLimitDialplan + `      <extension name="ai_voicebot_entry">
        <condition field="destination_number" expression="^ai_bot_(\d+)$">
          <action application="set" data="RECORD_STEREO=true"/>
          <action application="set" data="cc_voicebot_id=$1"/>
          <action application="set" data="cc_audio_stream_mode=bot"/>
          <action application="set" data="hangup_after_bridge=true"/>
          <action application="answer"/>
          <action application="sleep" data="200"/>
          <action application="park"/>
        </condition>
      </extension>
    </context>
  </section>
</document>
`
}

// sanitizeSIPDomain validates the requested SIP domain against a strict hostname
// / IPv4 label regex, falling back to `$${domain}` when empty or invalid.
func sanitizeSIPDomain(raw string) string {
	dom := strings.TrimSpace(raw)
	if dom == "" || len(dom) > 253 || hasControlChars(dom) {
		return "$${domain}"
	}
	if strings.HasPrefix(dom, ".") || strings.HasSuffix(dom, ".") || strings.Contains(dom, "..") {
		return "$${domain}"
	}
	for _, label := range strings.Split(dom, ".") {
		if !sipDomainLabelRe.MatchString(label) {
			return "$${domain}"
		}
	}
	return dom
}

// renderDirectoryXML 产出 mod_xml_curl directory 段应答。
// <user> 内的 params/variables 与 extdir 物化文件（directory/default/<ext>.xml）
// 字段对齐：password param、user_context/effective_caller_id_* 等 variables，
// 保证动态命中与文件兜底行为一致。411 目录字段（directory-visible/first_name/
// last_name）复用 extdir.DirectoryVars，两处一致。domain 经严格域名正则校验，
// 为空或非法时回落到 $${domain}（FS 全局域），合法时写入 <domain name="..."> 与
// cc_tenant_domain 通道变量以支持无状态多租户 SIP 域隔离。
func renderDirectoryXML(domain string, e store.Extension) string {
	label := e.Label
	if label == "" {
		label = "Ext " + e.Ext
	}
	dom := sanitizeSIPDomain(domain)
	tenantDomainVar := ""
	if dom != "$${domain}" {
		tenantDomainVar = fmt.Sprintf("\n          <variable name=\"cc_tenant_domain\" value=\"%s\"/>", fsXMLEscaper.Replace(dom))
	}
	// 语音信箱开启时补 vm-password param（与 extdir 物化文件同源，密码为空跟随分机号）。
	vmParam := ""
	if e.VMEnabled {
		vmParam = fmt.Sprintf("\n          <param name=\"vm-password\" value=\"%s\"/>", fsXMLEscaper.Replace(extdir.VMPasswordFor(e)))
	}
	return fmt.Sprintf(`<document type="freeswitch/xml">
  <section name="directory">
    <domain name="%s">
      <user id="%s">
        <params>
          <param name="password" value="%s"/>
          %s%s
        </params>
        <variables>
          <variable name="toll_allow" value="domestic,local"/>
          <variable name="accountcode" value="%s"/>
          <variable name="user_context" value="default"/>
          <variable name="effective_caller_id_name" value="%s"/>
          <variable name="effective_caller_id_number" value="%s"/>
          <variable name="callgroup" value="default"/>
          <variable name="RECORD_STEREO" value="true"/>%s%s
        </variables>
      </user>
    </domain>
  </section>
</document>
`,
		fsXMLEscaper.Replace(dom),
		fsXMLEscaper.Replace(e.Ext),
		fsXMLEscaper.Replace(e.Password),
		extdir.DialStringParam,
		vmParam,
		fsXMLEscaper.Replace(e.Ext),
		fsXMLEscaper.Replace(label),
		fsXMLEscaper.Replace(e.Ext),
		tenantDomainVar,
		extdir.DirectoryVars(e),
	)
}
