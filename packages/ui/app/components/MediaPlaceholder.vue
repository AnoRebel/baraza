<script setup lang="ts">
import { Download, Eye } from "lucide-vue-next";
import type { Component } from "vue";
import { Spinner } from "#layers/ui/app/components/ui/spinner";
import { readableSize } from "#layers/ui/app/lib/files";

/**
 * Media that has not been downloaded, in the place it will take: what it is
 * called, how much of somebody's data it would use, and the way to ask for it.
 */
withDefaults(
  defineProps<{
    name: string;
    /** In bytes, where it is known before asking. */
    size?: number;
    icon: Component;
    /** Whether pressing it is what downloads it. */
    offered?: boolean;
    /** What pressing it does, where that is not downloading a file. */
    action?: string;
    /** Asked for, and on its way. */
    busy?: boolean;
    /** Drawn as something else inside a button of the caller's own. */
    as?: "button" | "span";
  }>(),
  { size: undefined, action: undefined, offered: true, busy: false, as: "button" },
);

const { $t } = useI18n();
</script>

<template>
  <component
    :is="as"
    :type="as === 'button' ? 'button' : undefined"
    :aria-busy="busy || undefined"
    class="flex flex-col items-center justify-center gap-1 text-center"
    :class="
      as === 'button' &&
      'min-h-28 max-w-full min-w-44 rounded-lg border bg-surface px-3 py-2 text-foreground transition-colors hover:border-border-strong hover:bg-accent focus-visible:ring-2 focus-visible:ring-ring focus-visible:outline-none'
    "
  >
    <component :is="icon" class="size-5 shrink-0 text-muted-foreground" aria-hidden="true" />
    <span
      class="w-full truncate"
      :class="as === 'button' ? 'text-xs font-medium' : 'text-[0.6875rem]'"
      dir="auto"
      >{{ name }}</span
    >
    <span v-if="size !== undefined" class="text-[0.6875rem] text-muted-foreground">{{
      readableSize(size)
    }}</span>
    <span
      v-if="offered"
      class="mt-0.5 inline-flex items-center gap-1 rounded-md bg-primary px-2 py-1 text-[0.6875rem] font-medium text-primary-foreground"
    >
      <Spinner v-if="busy" size="sm" aria-hidden="true" />
      <component :is="action ? Eye : Download" v-else class="size-3 shrink-0" aria-hidden="true" />
      {{ action ?? $t("attachment.download") }}
    </span>
  </component>
</template>
