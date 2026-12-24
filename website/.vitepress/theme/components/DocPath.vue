<script setup lang="ts">
import { computed } from 'vue'
import { useData, withBase } from 'vitepress'

const { lang, page } = useData()
const en = computed(() => lang.value.startsWith('en'))
const labels: Record<string, [string, string]> = {
  guide: ['入门指南', 'Guide'],
  modules: ['功能模块', 'Modules'],
  frontend: ['前端开发', 'Frontend'],
  reference: ['参考手册', 'Reference'],
  'changelog.md': ['更新日志', 'Changelog'],
}
const section = computed(() => labels[page.value.relativePath.replace(/^en\//, '').split('/')[0]])
const currentTitle = computed(() => {
  const title = page.value.title?.trim()
  if (!title || !section.value) return ''
  return title === section.value[en.value ? 1 : 0] ? '' : title
})
</script>

<template>
  <nav v-if="section" class="doc-path" :aria-label="en ? 'Breadcrumb' : '文档路径'">
    <a :href="withBase(en ? '/en/' : '/')">{{ en ? 'Docs' : '文档' }}</a>
    <span class="doc-path-sep" aria-hidden="true">›</span>
    <span>{{ section[en ? 1 : 0] }}</span>
    <template v-if="currentTitle">
      <span class="doc-path-sep" aria-hidden="true">›</span>
      <span class="doc-path-current" aria-current="page">{{ currentTitle }}</span>
    </template>
  </nav>
</template>
