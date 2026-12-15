<script setup lang="ts">
import { computed } from 'vue'
import { useData, withBase } from 'vitepress'
import { SITE_META } from '../../site-meta'
import ForgeIcon from './ForgeIcon.vue'

const { lang } = useData()
const en = computed(() => lang.value.startsWith('en'))
const { stack } = SITE_META
const tech = [
  ['Go', stack.go.split('.').slice(0, 2).join('.')],
  ['React', `React ${stack.react}`],
  ['Antdesign', `Ant Design ${stack.antd}`],
  ['Postgresql', 'PostgreSQL'],
  ['Redis', 'Redis'],
  ['Docker', 'Docker'],
]
</script>

<template>
  <section class="gf-hero">
    <div class="gf-wrap hero-inner">
      <div class="hero-copy">
        <a class="release-version" :href="SITE_META.release.url" target="_blank" rel="noopener">
          <span>{{ SITE_META.release.tag }}</span> {{ en ? 'Release notes' : '查看版本更新' }}
          <ForgeIcon name="ArrowUpRight" />
        </a>
        <h1>Gopher<em>Forge</em></h1>
        <h2>{{ en ? 'Open-source Go microservices' : '开源 Go 微服务脚手架' }}</h2>
        <p v-if="en">One React console for {{ SITE_META.architecture.goServices }} API services.<br>Start with roles and tenants. Add workflows, tickets and AI when you need them.</p>
        <p v-else>用一套 React 管理台连接 {{ SITE_META.architecture.goServices }} 个 API 服务。<br>从权限和多租户起步，按需接入审批、工单与 AI。</p>
        <div class="hero-actions">
          <a class="get-started" :href="withBase(en ? '/en/guide/getting-started.html' : '/guide/getting-started.html')">
            {{ en ? 'Get started' : '快速开始' }} <ForgeIcon name="ArrowRight" />
          </a>
          <a class="open-demo" :href="SITE_META.urls.demo" target="_blank" rel="noopener">
            <ForgeIcon name="CirclePlay" /> {{ en ? 'Live demo' : '在线体验' }}
          </a>
        </div>
      </div>
      <div class="hero-art">
        <svg class="draft-lines" viewBox="0 0 600 390" fill="none" aria-hidden="true">
          <path d="M-20 275L485 25M142 402L624 166M58 94L558 342" stroke="currentColor" stroke-width=".9" stroke-dasharray="4 5"/>
          <path d="M31 57h12m-6-6v12M540 51h13m-6.5-6.5v13M560 346h12m-6-6v12M45 333h12m-6-6v12" stroke="currentColor" stroke-width="1.35"/>
          <path d="M119 81h6v6h-6zM502 115h7v7h-7zM11 255h6v6h-6zM428 373h5v5h-5z" fill="var(--gf-orange)"/>
        </svg>
        <img :src="withBase('/brand/assembly.webp')" width="1536" height="1024" fetchpriority="high"
          :alt="en ? 'A gopher engineer with a modular server' : '戴橙色耳罩的地鼠工程师与模块化服务器'" />
      </div>
    </div>
  </section>
  <div class="tech-line">
    <div class="tech-strip gf-wrap">
      <span v-for="[name, title] in tech" :key="name" :aria-label="name === 'Go' ? 'Go ' + title : undefined">
        <ForgeIcon :name="name" />{{ title }}
      </span>
    </div>
  </div>
</template>
