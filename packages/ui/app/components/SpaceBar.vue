<script setup lang="ts">
/**
 * How much of a limit is used, drawn. Beside words that say the same, so a
 * screen reader is not told of it.
 */
const props = defineProps<{ used: number; limit: number }>();
const share = computed(() => Math.min(100, (props.used / props.limit) * 100));
</script>

<template>
  <div v-if="limit" class="h-2 overflow-hidden rounded-full bg-muted" aria-hidden="true">
    <div
      class="h-full rounded-full"
      :class="share >= 90 ? 'bg-destructive' : 'bg-primary'"
      :style="{ width: `${share}%` }"
    />
  </div>
</template>
