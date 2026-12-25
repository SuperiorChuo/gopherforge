<script setup lang="ts">
import { computed } from 'vue'
import { useData, withBase } from 'vitepress'

const { lang, page } = useData()
const en = computed(() => lang.value.startsWith('en'))
const sections: Record<string, { zh: string; en: string; landing?: string }> = {
  guide: { zh: '入门指南', en: 'Guide', landing: '/guide/getting-started.html' },
  modules: { zh: '功能模块', en: 'Modules', landing: '/modules/' },
  frontend: { zh: '前端开发', en: 'Frontend', landing: '/frontend/overview.html' },
  reference: { zh: '参考手册', en: 'Reference', landing: '/reference/api.html' },
  'changelog.md': { zh: '更新日志', en: 'Changelog' },
}
const cleanRel = computed(() => page.value.relativePath.replace(/^en\//, ''))
const section = computed(() => sections[cleanRel.value.split('/')[0]])
const sectionHref = computed(() => {
  const landing = section.value?.landing
  if (!landing) return ''
  const currentAsUrl = '/' + cleanRel.value.replace(/index\.md$/, '').replace(/\.md$/, '.html')
  if (currentAsUrl === landing) return ''
  return withBase(`${en.value ? '/en' : ''}${landing}`)
})
const currentTitle = computed(() => {
  const title = page.value.title?.trim()
  if (!title || !section.value) return ''
  return title === (en.value ? section.value.en : section.value.zh) ? '' : title
})
</script>

<template>
  <nav v-if="section" class="doc-path" :aria-label="en ? 'Breadcrumb' : '文档路径'">
    <a class="doc-path-home" :href="withBase(en ? '/en/' : '/')">{{ en ? 'Docs' : '文档' }}</a>
    <span class="doc-path-sep" aria-hidden="true">›</span>
    <a v-if="sectionHref" class="doc-path-section" :href="sectionHref">{{ en ? section.en : section.zh }}</a>
    <span v-else>{{ en ? section.en : section.zh }}</span>
    <template v-if="currentTitle">
      <span class="doc-path-sep" aria-hidden="true">›</span>
      <span class="doc-path-current" aria-current="page">{{ currentTitle }}</span>
    </template>
  </nav>
</template>
