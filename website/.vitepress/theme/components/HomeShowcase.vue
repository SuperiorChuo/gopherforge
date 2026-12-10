<script setup lang="ts">
import { useData, withBase } from 'vitepress'
import { computed, ref } from 'vue'
import { SITE_META } from '../../site-meta'

const { isDark, lang } = useData()
const isEnglish = computed(() => lang.value.startsWith('en'))
const activeKey = ref('dashboard')
const tabRefs = ref<HTMLButtonElement[]>([])

const views = computed(() => isEnglish.value ? [
  { key: 'dashboard', label: 'Overview', caption: 'Dashboard · personal ops strip & theme-aware screenshot', alt: 'GopherForge dashboard' },
  { key: 'ai-agents', label: 'AI Agents', caption: 'AI Agent Infra · runs, HITL approvals, sessions & MCP tools', alt: 'GopherForge AI Agent workbench' },
  { key: 'org-chart', label: 'Org Chart', caption: 'HR Org Chart · hybrid GraphCanvas layout & headcount', alt: 'GopherForge HR organization chart' },
  { key: 'gateway-topology', label: 'Gateway Topology', caption: 'Traefik Gateway · live route topology & health telemetry', alt: 'GopherForge Traefik gateway topology' },
  { key: 'perm-trace', label: 'Permission Trace', caption: 'Permission Diagnostics · visual RBAC/package/scope decision graph', alt: 'GopherForge permission trace graph' },
  { key: 'login', label: 'Login & 2FA', caption: 'Multi-tenant login & TOTP verification', alt: 'GopherForge login and 2FA' },
  { key: 'users', label: 'Users', caption: 'Users & organization directory', alt: 'GopherForge user management' },
  { key: 'roles', label: 'Roles & Scope', caption: 'Roles & data-scope control', alt: 'GopherForge roles and data scope' },
  { key: 'mysql', label: 'PostgreSQL', caption: 'PostgreSQL & resource monitoring', alt: 'GopherForge PostgreSQL monitoring' },
  { key: 'redis', label: 'Redis', caption: 'Redis memory & keyspace monitoring', alt: 'GopherForge Redis monitoring' },
] : [
  { key: 'dashboard', label: '系统概览', caption: '系统概览 · 个人待办聚合与亮暗双主题', alt: 'GopherForge 系统概览' },
  { key: 'ai-agents', label: 'AI Agent 基座', caption: 'AI Agent 工作台 · 审批收件箱 / 多轮会话 / MCP 工具', alt: 'GopherForge AI Agent 工作台' },
  { key: 'org-chart', label: 'HR 组织架构图', caption: 'HR 混合布局组织架构图 · 部门层级与在编实线', alt: 'GopherForge HR 组织架构图' },
  { key: 'gateway-topology', label: '网关路由拓扑', caption: 'Traefik 网关拓扑 · 实时路由与微服务健康态', alt: 'GopherForge Traefik 网关拓扑' },
  { key: 'perm-trace', label: '权限裁决溯源', caption: '权限诊断溯源图 · 角色 / 套餐 / 数据范围可视化裁决', alt: 'GopherForge 权限裁决溯源图' },
  { key: 'login', label: '登录与 2FA', caption: '登录与租户 / 二步验证', alt: 'GopherForge 登录与二步验证' },
  { key: 'users', label: '用户管理', caption: '用户与组织权限管理', alt: 'GopherForge 用户管理' },
  { key: 'roles', label: '角色与数据范围', caption: '角色与数据范围控制', alt: 'GopherForge 角色与数据范围' },
  { key: 'mysql', label: '数据库监控', caption: 'PostgreSQL 与资源监控', alt: 'GopherForge 数据库监控' },
  { key: 'redis', label: 'Redis 监控', caption: 'Redis 实时监控与键空间', alt: 'GopherForge Redis 监控' },
])

const activeView = computed(() => views.value.find(view => view.key === activeKey.value) ?? views.value[0])
const screenshot = computed(() => {
  const suffix = isDark.value ? '' : '-light'
  return withBase(`/screenshots/${activeView.value.key}${suffix}.png`)
})

function onTabKeydown(event: KeyboardEvent, index: number) {
  const count = views.value.length
  let nextIndex = -1
  if (event.key === 'ArrowRight') nextIndex = (index + 1) % count
  else if (event.key === 'ArrowLeft') nextIndex = (index - 1 + count) % count
  else if (event.key === 'Home') nextIndex = 0
  else if (event.key === 'End') nextIndex = count - 1
  if (nextIndex < 0) return
  event.preventDefault()
  activeKey.value = views.value[nextIndex].key
  tabRefs.value[nextIndex]?.focus()
}
</script>

<template>
  <section class="home-showcase">
    <div class="home-showcase-heading">
      <span class="section-kicker">{{ isEnglish ? 'REAL INTERFACE' : '真实界面' }}</span>
      <h2>{{ isEnglish ? 'The console, not a mockup' : '这里展示的就是控制台' }}</h2>
      <p>{{ isEnglish ? 'Every screenshot follows the current light or dark theme. Switch views below or open the demo to explore the same routes with mock data.' : '所有截图都会跟随当前亮暗主题切换；切换下方视图或打开在线 Demo，页面、路由和交互与真实控制台一致。' }}</p>
    </div>

    <div class="showcase-tabs" role="tablist" :aria-label="isEnglish ? 'Console screenshots' : '控制台界面视图'">
      <button
        v-for="(view, index) in views"
        :id="`showcase-tab-${view.key}`"
        :key="view.key"
        ref="tabRefs"
        type="button"
        role="tab"
        class="showcase-tab"
        :class="{ active: activeKey === view.key }"
        :aria-selected="activeKey === view.key"
        :aria-controls="`showcase-panel-${view.key}`"
        :tabindex="activeKey === view.key ? 0 : -1"
        @click="activeKey = view.key"
        @keydown="onTabKeydown($event, index)"
      >
        {{ view.label }}
      </button>
    </div>

    <figure
      :id="`showcase-panel-${activeView.key}`"
      class="showcase-frame"
      role="tabpanel"
      :aria-labelledby="`showcase-tab-${activeView.key}`"
      tabindex="0"
    >
      <a :href="SITE_META.urls.demo" target="_blank" rel="noopener noreferrer">
        <img :src="screenshot" :alt="activeView.alt" width="1432" height="895" loading="lazy" decoding="async" />
      </a>
      <figcaption>
        <span>{{ activeView.caption }}</span>
        <a :href="SITE_META.urls.demo" target="_blank" rel="noopener noreferrer">{{ isEnglish ? 'Open Live Demo' : '打开在线 Demo' }} <span>→</span></a>
      </figcaption>
    </figure>

    <ul class="showcase-facts" :aria-label="isEnglish ? 'Interface facts' : '界面说明'">
      <li>{{ isEnglish ? 'Real application routes' : '真实应用路由' }}</li>
      <li>{{ isEnglish ? 'Mock data is clearly labelled' : '演示数据明确标注' }}</li>
      <li>{{ isEnglish ? 'Light and dark themes' : '亮暗双主题' }}</li>
    </ul>
  </section>
</template>
