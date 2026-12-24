<script setup lang="ts">
import type { FileGroup } from "@baraza/types";

/** Which type of file a list shows, or all of them. */
const group = defineModel<FileGroup | null>({ required: true });

const { $t, $ts } = useI18n();

const choices: [FileGroup | null, string][] = [
  [null, "files.type.all"],
  ["photos", "files.type.photos"],
  ["videos", "files.type.videos"],
  ["audio", "files.type.audio"],
  ["documents", "files.type.documents"],
  ["other", "files.type.other"],
];
</script>

<template>
  <div role="group" class="flex flex-wrap" :aria-label="$ts('files.typeLabel')">
    <!-- The whole height answers a finger; only the pill inside is drawn. -->
    <button
      v-for="[value, name] in choices"
      :key="name"
      type="button"
      class="group/type grid min-h-11 min-w-11 place-items-center px-0.5 outline-none"
      :aria-pressed="group === value"
      @click="group = value"
    >
      <span
        class="rounded-full border px-2 py-1 text-xs font-medium transition-colors group-focus-visible/type:ring-2 group-focus-visible/type:ring-ring"
        :class="
          group === value
            ? 'border-primary bg-primary text-primary-foreground'
            : 'bg-surface text-foreground group-hover/type:bg-accent'
        "
      >
        {{ $t(name) }}
      </span>
    </button>
  </div>
</template>
