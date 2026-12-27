<script setup lang="ts">
/** The files a question is about, all of them however many. */
defineProps<{ names: string[] }>();
const { $ts } = useI18n();
</script>

<template>
  <ul
    class="mt-1 max-h-36 list-none overflow-y-auto rounded-sm text-sm break-words text-muted-foreground focus-visible:ring-2 focus-visible:ring-ring focus-visible:outline-none"
    :tabindex="names.length > 1 ? 0 : undefined"
    :aria-label="$ts('files.title')"
  >
    <li v-for="(name, at) in names" :key="at" dir="auto" class="text-left">{{ name }}</li>
  </ul>
</template>
