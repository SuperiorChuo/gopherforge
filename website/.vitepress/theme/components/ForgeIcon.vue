<script setup lang="ts">
import { withBase } from 'vitepress'
defineProps<{ name: string }>()
</script>

<template>
  <svg aria-hidden="true" class="gf-icon" :class="name">
    <use :href="withBase('/brand/icons.svg') + '#' + name" />
  </svg>
</template>
