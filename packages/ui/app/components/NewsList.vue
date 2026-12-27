<script setup lang="ts">
import {
  compareVersions,
  groupsOf,
  spokenVersion,
  type VersionNews,
} from "#layers/ui/app/lib/whats-new";

/**
 * What is new in each version, newest first, as plain text.
 *
 * Its headings begin at the third level, so it goes under a second.
 */
const props = defineProps<{
  news?: VersionNews[] | null;
  /** Name the version even where there is only one. */
  named?: boolean;
}>();

defineSlots<{
  /** What to say where there are no words. */
  default?: () => unknown;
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
const headed = computed(() => props.named || versions.value.length > 1);
</script>

<template>
  <section v-for="each in versions" :key="each.version" class="space-y-3">
    <h3 v-if="headed" class="text-sm font-semibold">Baraza {{ spokenVersion(each.version) }}</h3>
    <div v-for="group in each.groups" :key="group.name">
      <component :is="headed ? 'h4' : 'h3'" class="text-xs font-medium text-muted-foreground">
        {{ $t(names[group.name]) }}
      </component>
      <ul class="mt-1 list-disc space-y-1 pl-5 text-sm">
        <li v-for="(line, at) in group.lines" :key="at" class="break-words">{{ line }}</li>
      </ul>
    </div>
  </section>
  <slot v-if="!versions.length" />
</template>
