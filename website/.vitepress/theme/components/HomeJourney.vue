<script setup lang="ts">
import { computed, onBeforeUnmount, ref } from 'vue'
import { useData, withBase } from 'vitepress'
import { SITE_META } from '../../site-meta'
import ForgeIcon from './ForgeIcon.vue'

const { lang } = useData()
const en = computed(() => lang.value.startsWith('en'))
const link = (path: string) => withBase(`${en.value ? '/en' : ''}/${path}.html`)
const engines = ref(false)
const copiedCmd = ref('')
let copiedTimer: ReturnType<typeof setTimeout> | undefined

async function copyCommand(cmd: string) {
  try {
    if (navigator.clipboard?.writeText) {
      await navigator.clipboard.writeText(cmd)
    } else {
      const input = document.createElement('textarea')
      input.value = cmd
      input.setAttribute('readonly', '')
      input.style.position = 'fixed'
      input.style.opacity = '0'
      document.body.appendChild(input)
      input.select()
      document.execCommand('copy')
      document.body.removeChild(input)
    }
    copiedCmd.value = cmd
    if (copiedTimer) clearTimeout(copiedTimer)
    copiedTimer = setTimeout(() => {
      if (copiedCmd.value === cmd) copiedCmd.value = ''
    }, 1800)
  } catch {
    copiedCmd.value = ''
  }
}

onBeforeUnmount(() => {
  if (copiedTimer) clearTimeout(copiedTimer)
})
const cards = [
  ['getting-started', '本地启动', '用 Compose 启动管理台。', 'Run locally', 'Start the console with Docker Compose.'],
  ['architecture', '架构总览', '从网关追踪到 Go 服务。', 'Architecture', 'Trace a request from the gateway to Go.'],
  ['extend', '二次开发', '给项目添加一个业务服务。', 'Extend the stack', 'Connect a new service to the gateway.'],
]
const services = [
  ['auth', 'KeyRound', '认证', 'Authentication', 'auth'],
  ['identity', 'Users', '组织与权限', 'Access control', 'rbac'],
  ['system', 'Settings2', '系统管理', 'System', 'system'],
  ['audit', 'ScrollText', '审计', 'Audit', 'audit'],
  ['file', 'Folder', '文件', 'Files', 'file'],
  ['monitor', 'Activity', '监控', 'Monitoring', 'observability'],
  ['notify', 'Bell', '通知', 'Notifications', 'notify'],
  ['ai', 'Sparkles', 'AI 助手', 'AI assistants', 'ai'],
  ['bpm', 'Workflow', '流程审批', 'Workflows', 'bpm'],
  ['im', 'MessagesSquare', '即时通讯', 'Messaging', 'im'],
  ['cc', 'Headphones', '呼叫中心', 'Call center', 'cc'],
  ['ticket', 'Tickets', '工单', 'Tickets', 'ticket'],
]
</script>

<template>
  <div class="gf-wrap">
    <section class="journey">
      <div class="home-row">
        <h2>{{ en ? 'Start here' : '从这里开始' }}</h2>
        <a :href="SITE_META.urls.repository + (en ? '/wiki/GopherForge-Wiki' : '/wiki')">
          {{ en ? 'Project wiki' : '项目 Wiki' }} <ForgeIcon name="ArrowUpRight" />
        </a>
      </div>
      <div class="journey-cards">
        <a v-for="([path, title, details, titleEn, detailsEn], index) in cards" :key="path" :href="link('guide/' + path)">
          <span class="kit" aria-hidden="true" :style="{ backgroundPosition: index * 50 + '% center' }"></span>
          <span><b>{{ en ? titleEn : title }}</b><small>{{ en ? detailsEn : details }}</small></span>
          <ForgeIcon name="ArrowUpRight" />
        </a>
      </div>
    </section>

    <section class="explore">
      <div class="home-row">
        <h2>{{ en ? 'Explore services' : '探索服务' }}</h2>
        <div class="service-switch" role="group" :aria-label="en ? 'Filter services' : '服务类型'">
          <button type="button" :aria-pressed="!engines" @click="engines = false">{{ en ? 'Platform' : '平台服务' }} 7</button>
          <button type="button" :aria-pressed="engines" @click="engines = true">{{ en ? 'Engines' : '业务引擎' }} 5</button>
        </div>
      </div>
      <div class="service-grid">
        <a v-for="([id, icon, title, titleEn, slug], index) in services" v-show="engines === (index >= 7)"
          :key="id" :href="link('modules/' + slug)">
          <ForgeIcon :name="icon" />
          <span><b>{{ en ? titleEn : title }}</b><small>{{ id }}-service</small></span>
        </a>
      </div>
    </section>

    <details class="command-list">
      <summary>{{ en ? 'Development commands and guides' : '常用开发命令与文档' }}</summary>
      <p>{{ en ? 'From the repository root, after completing setup' : '完成环境配置后，在仓库根目录执行。' }}</p>
      <div v-for="(cmd, i) in SITE_META.homepageCommands" :key="cmd" class="terminal-command">
        <code>{{ cmd }}</code>
        <span>{{ (en ? ['Start services', 'Check the API', 'Run tests'] : ['启动服务', '验证 API', '运行测试'])[i] }}</span>
        <button
          type="button"
          class="cmd-copy"
          :data-copied="copiedCmd === cmd ? 'true' : undefined"
          :aria-label="(en ? 'Copy command: ' : '复制命令：') + cmd"
          @click="copyCommand(cmd)"
        >
          {{ copiedCmd === cmd ? (en ? 'Copied' : '已复制') : (en ? 'Copy' : '复制') }}
        </button>
      </div>
      <div class="more-guides">
        <a :href="link('frontend/overview')">{{ en ? 'Frontend' : '前端开发' }}</a>
        <a :href="link('reference/api')">{{ en ? 'API reference' : 'API 参考' }}</a>
        <a :href="link('reference/deployment')">{{ en ? 'Deployment' : '生产部署' }}</a>
        <a :href="link('reference/kubernetes')">{{ en ? 'Kubernetes & Helm' : 'Kubernetes 与 Helm' }}</a>
        <a :href="link('reference/benchmarks')">{{ en ? 'Benchmarks & SLO' : '性能基线与 SLO' }}</a>
        <a :href="link('reference/upgrade')">{{ en ? 'Upgrades' : '版本升级' }}</a>
      </div>
    </details>
  </div>
</template>
