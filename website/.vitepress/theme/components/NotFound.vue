<script setup lang="ts">
import { computed } from 'vue'
import { useRoute, withBase } from 'vitepress'
import { SITE_META } from '../../site-meta'

const route = useRoute()
const en = computed(() => route.path.includes('/en/'))
const p = (slug: string) => withBase(`${en.value ? '/en' : ''}${slug}`)
</script>

<template>
  <div class="gf-not-found">
    <div class="gf-nf-card">
      <p class="gf-nf-code">404</p>
      <h1>{{ en ? 'Page not found' : '页面未找到' }}</h1>
      <p class="gf-nf-desc">
        {{
          en
            ? 'The document path may have moved or been renamed in v2.5.0. Jump back to one of the main entry points below or use Search (⌘K).'
            : '该文档路径可能在 v2.5.0 中已迁移或重命名。可直接从下方常用入口继续浏览，或按 ⌘K 全局搜索文档。'
        }}
      </p>
      <div class="gf-nf-actions">
        <a class="gf-nf-primary" :href="p('/')">{{ en ? 'Docs Home' : '返回文档首页' }}</a>
        <a :href="p('/guide/getting-started.html')">{{ en ? 'Getting Started' : '快速开始' }}</a>
        <a :href="p('/guide/architecture.html')">{{ en ? 'Architecture' : '架构总览' }}</a>
        <a :href="p('/reference/kubernetes.html')">{{ en ? 'Kubernetes & Helm' : 'Kubernetes 与 Helm' }}</a>
        <a :href="p('/reference/api.html')">{{ en ? 'API Reference' : 'API 参考' }}</a>
        <a :href="SITE_META.urls.demo" target="_blank" rel="noopener noreferrer">{{ en ? 'Live Demo ↗' : '在线体验 ↗' }}</a>
      </div>
    </div>
  </div>
</template>

<style scoped>
.gf-not-found {
  display: grid;
  place-items: center;
  min-height: calc(100vh - var(--vp-nav-height) - 120px);
  padding: 48px 20px;
}
.gf-nf-card {
  width: 100%;
  max-width: 620px;
  padding: clamp(28px, 4vw, 44px);
  border-radius: 16px;
  border: 1px solid var(--vp-c-divider);
  background: var(--vp-c-bg-soft);
  box-shadow: var(--gf-shadow), inset 0 1px 0 rgba(255, 255, 255, 0.07);
  text-align: center;
}
.gf-nf-code {
  display: inline-block;
  padding: 4px 12px;
  border-radius: 999px;
  background: var(--vp-c-brand-soft);
  color: var(--vp-c-brand-1);
  font: 750 13px/1.4 var(--vp-font-family-mono);
  font-variant-numeric: tabular-nums;
  letter-spacing: 0.08em;
}
.gf-nf-card h1 {
  margin: 16px 0 10px;
  font-size: clamp(24px, 3vw, 32px);
  font-weight: 750;
  letter-spacing: -0.025em;
  color: var(--vp-c-text-1);
}
.gf-nf-desc {
  margin: 0 auto 26px;
  max-width: 46ch;
  font-size: 14.5px;
  line-height: 1.75;
  color: var(--vp-c-text-2);
}
.gf-nf-actions {
  display: flex;
  flex-wrap: wrap;
  justify-content: center;
  gap: 10px;
}
.gf-nf-actions a {
  display: inline-flex;
  align-items: center;
  padding: 8px 14px;
  border-radius: 9px;
  border: 1px solid var(--vp-c-divider);
  background: var(--vp-c-bg);
  color: var(--vp-c-text-1);
  font-size: 13.5px;
  font-weight: 600;
  text-decoration: none;
  transition: border-color 180ms cubic-bezier(0.22, 1, 0.36, 1), color 180ms cubic-bezier(0.22, 1, 0.36, 1), transform 180ms cubic-bezier(0.22, 1, 0.36, 1);
}
.gf-nf-actions a:hover {
  border-color: var(--vp-c-brand-1);
  color: var(--vp-c-brand-1);
  transform: translateY(-1px);
}
.gf-nf-actions a.gf-nf-primary {
  background: var(--vp-c-brand-3);
  border-color: transparent;
  color: #fff;
}
.gf-nf-actions a.gf-nf-primary:hover {
  background: #174adf;
  color: #fff;
}
</style>
