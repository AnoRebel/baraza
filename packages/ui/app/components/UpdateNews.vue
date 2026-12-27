<script setup lang="ts">
import { onKeyStroke, useTimeoutFn } from "@vueuse/core";
import { FocusScope } from "reka-ui";

import { onPageChange, useQuietMoment } from "#layers/ui/app/composables/useQuietMoment";
import {
  compareVersions,
  groupsOf,
  spokenVersion,
  type VersionNews,
} from "#layers/ui/app/lib/whats-new";

/**
 * Says that a new version is ready, and what is new in it.
 *
 * It opens by itself, so it waits for a moment when it interrupts nobody. Put
 * it on the page as soon as there is something to say, and take it away when
 * it says it was put off. How the version is fetched and applied is for
 * whoever shows it.
 */
const props = defineProps<{
  /** The version that is ready, as x.y.z. */
  version: string;
  /** What is new in it, and in any others since the one running. */
  news?: VersionNews[] | null;
  /** Whether the version is being fetched or applied. */
  busy?: boolean;
  /** Where to read more. */
  more?: string;
}>();

defineSlots<{
  /** How far along it is, or anything else to know before pressing. */
  progress?: () => unknown;
  buttons: () => unknown;
}>();

const emit = defineEmits<{
  /** Escape, or a press outside. The button for it is among the buttons. */
  later: [];
}>();

const { $t, $getLocale } = useI18n();

const names = {
  new: "room.newRepliesDivider",
  better: "update.better",
  fixed: "update.fixed",
} as const;

const versions = computed(() =>
  [...(props.news ?? [])]
    .sort((a, b) => compareVersions(b.version, a.version))
    .map((each) => ({ version: each.version, groups: groupsOf(each, $getLocale()) }))
    .filter(({ groups }) => groups.length),
);
const several = computed(() => versions.value.length > 1);

const open = ref(false);
const quiet = useQuietMoment();
// A second of quiet, so that it does not come up under a finger that has just
// closed something else.
const { start, stop } = useTimeoutFn(() => (open.value = true), 1_000, { immediate: false });
watch(quiet, (now) => (now ? start() : stop()), { immediate: true });

/*
 * Once open it stays, except that somebody calling is never behind it: a ring,
 * and anything else that needs an answer, is a small window in a corner which
 * this would cover. It makes way, and comes back at the next quiet moment.
 */
onPageChange(() => {
  if (document.querySelector('[role="alertdialog"]')) open.value = false;
});

const panel = useTemplateRef<HTMLElement>("panel");
const title = useId();

// What was pressed may have no more to do once it is busy, and a button that
// is switched off lets go of the keyboard.
watch(
  () => props.busy,
  () => {
    const at = document.activeElement;
    if (panel.value && (!panel.value.contains(at) || at?.matches(":disabled"))) panel.value.focus();
  },
  { flush: "post" },
);

onKeyStroke("Escape", (event) => {
  // One still held down was meant for whatever it closed before this.
  if (!open.value || event.repeat) return;
  event.preventDefault();
  emit("later");
});
</script>

<template>
  <Transition name="motion-fade" appear>
    <!-- A modal backdrop. Escape, which does the same, is handled above. -->
    <!-- eslint-disable-next-line vuejs-accessibility/no-static-element-interactions, vuejs-accessibility/click-events-have-key-events -->
    <div
      v-if="open"
      class="fixed inset-0 z-50 flex items-center justify-center bg-background/70 p-4 backdrop-blur-sm"
      @click.self="!props.busy && emit('later')"
    >
      <!-- The keyboard starts on the window rather than on a button, so that
           an Enter meant for something else does not answer it. The window
           itself scrolls, so the arrow keys move a long list from the start. -->
      <FocusScope as-child trapped loop @mount-auto-focus.prevent="panel?.focus()">
        <div
          ref="panel"
          data-update-news
          class="flex max-h-[90dvh] w-[min(30rem,100%)] flex-col scroll-pb-28 overflow-y-auto rounded-xl border border-border bg-card shadow-2xl outline-none"
          tabindex="-1"
          role="dialog"
          aria-modal="true"
          :aria-labelledby="title"
        >
          <div class="space-y-4 p-4">
            <h2 :id="title" class="text-sm font-semibold">
              {{ $t("update.newsTitle", { version: spokenVersion(props.version) }) }}
            </h2>

            <section v-for="each in versions" :key="each.version" class="space-y-3">
              <h3 v-if="several" class="text-sm font-semibold">
                Baraza {{ spokenVersion(each.version) }}
              </h3>
              <div v-for="group in each.groups" :key="group.name">
                <component
                  :is="several ? 'h4' : 'h3'"
                  class="text-xs font-medium text-muted-foreground"
                >
                  {{ $t(names[group.name]) }}
                </component>
                <ul class="mt-1 list-disc space-y-1 pl-5 text-sm">
                  <li v-for="(line, at) in group.lines" :key="at" class="break-words">
                    {{ line }}
                  </li>
                </ul>
              </div>
            </section>
            <p v-if="!versions.length" class="text-sm">{{ $t("update.ready") }}</p>

            <a
              v-if="props.more"
              :href="props.more"
              target="_blank"
              rel="noopener noreferrer"
              class="inline-block text-sm text-primary hover:underline"
            >
              {{ $t("action.moreDetails") }}
            </a>
          </div>

          <div class="sticky bottom-0 mt-auto space-y-3 border-t bg-card p-4">
            <slot name="progress" />
            <div class="flex flex-wrap justify-end gap-2"><slot name="buttons" /></div>
          </div>
        </div>
      </FocusScope>
    </div>
  </Transition>
</template>
