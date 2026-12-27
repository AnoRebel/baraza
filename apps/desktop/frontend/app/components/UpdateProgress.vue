<script setup lang="ts">
/**
 * What a download is doing, as it does it: an AppImage is large, and a button
 * greyed out for half a minute says nothing.
 *
 * Read out only as one stage follows another. The megabytes change ten times a
 * second, and a screen reader told of each would never stop.
 */
defineOptions({ inheritAttrs: false });

const { $t, $ts } = useI18n();
const { step, progress } = useUpdates();

/** Megabytes, to one place: an AppImage is a hundred and more of them. */
const megabytes = (bytes: number) => (bytes / 1_000_000).toFixed(1);
const percent = computed(() =>
  progress.value?.total ? Math.round((progress.value.written / progress.value.total) * 100) : null,
);

const stage = computed(() => {
  if (!step.value) return "";
  if (step.value === "downloading") return $ts("desktop.updates.downloadStarting");
  return $ts(`desktop.updates.${step.value}`);
});

/*
 * The window can be open over a page that shows this too. One of them speaks:
 * the window, as long as there is one.
 */
const status = useTemplateRef<HTMLElement>("status");
const said = ref("");
watch(stage, (now) => {
  const window = document.querySelector("[data-update-news]");
  said.value = !window || window.contains(status.value) ? now : "";
});
</script>

<template>
  <p ref="status" class="sr-only" role="status">{{ said }}</p>
  <div v-if="step" v-bind="$attrs">
    <template v-if="step === 'downloading'">
      <div
        class="h-1.5 w-full overflow-hidden rounded-full bg-muted"
        role="progressbar"
        :aria-valuenow="percent ?? undefined"
        aria-valuemin="0"
        aria-valuemax="100"
        :aria-label="$ts('desktop.updates.downloadingLabel')"
      >
        <div
          class="h-full rounded-full bg-primary transition-[width] duration-300"
          :class="percent === null && 'w-1/3 animate-pulse'"
          :style="percent === null ? undefined : { width: `${percent}%` }"
        />
      </div>
      <p class="mt-1.5 text-xs text-muted-foreground tabular">
        <template v-if="progress && progress.total">
          {{
            $t("desktop.updates.downloadedOf", {
              done: megabytes(progress.written),
              total: megabytes(progress.total),
              rate: megabytes(progress.rate),
            })
          }}
        </template>
        <template v-else>{{ stage }}</template>
      </p>
    </template>
    <p v-else class="flex items-center gap-2 text-xs text-muted-foreground">
      <span class="size-3 animate-spin rounded-full border-2 border-current border-t-transparent" />
      {{ stage }}
    </p>
  </div>
</template>
