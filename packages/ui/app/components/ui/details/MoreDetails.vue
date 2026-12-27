<script setup lang="ts">
import { ChevronRight } from "lucide-vue-next";

/**
 * What went wrong in the server's own words, folded away under a plain line.
 *
 * Most people need to know what to do next, and the cause is for whoever they
 * ask for help. The native element, which already opens by keyboard and says
 * whether it is open.
 */
const props = defineProps<{
  /** What it is called, where "More details" is already something else. */
  label?: string;
}>();

const { $t } = useI18n();
</script>

<template>
  <details class="group/details text-xs text-muted-foreground">
    <summary
      class="flex min-h-11 w-fit cursor-pointer items-center gap-1 rounded-md px-1 focus-visible:ring-2 focus-visible:ring-ring focus-visible:outline-none"
    >
      <ChevronRight
        class="size-3.5 transition-transform group-open/details:rotate-90 motion-reduce:transition-none"
        aria-hidden="true"
      />
      {{ props.label ?? $t("action.moreDetails") }}
    </summary>
    <div class="px-1 break-words"><slot /></div>
  </details>
</template>
