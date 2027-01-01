<script setup lang="ts">
import type { Component } from "vue";

import { Button } from "#layers/ui/app/components/ui/button";
import { loadCalendar } from "#layers/ui/app/lib/calendar";
import { dateLocale } from "#layers/ui/app/lib/dates";

/**
 * The date picker, fetched when it is first shown. Takes what the picker takes.
 *
 * It may not come: with no connection, or from a page left open while the
 * server moved to a new version, whose files have other names. The second is
 * cured only by a reload, so the words name that too.
 */

defineOptions({ inheritAttrs: false });

const { $t } = useI18n();
const picker = shallowRef<Component>();
const failed = ref(false);
const place = ref<HTMLElement | null>(null);

async function load() {
  failed.value = false;
  try {
    picker.value = await loadCalendar();
  } catch {
    failed.value = true;
  }
}
void load();

function again() {
  // The button goes as it is pressed, and would take the keyboard with it.
  place.value?.focus();
  void load();
}
</script>

<template>
  <div ref="place" tabindex="-1" class="outline-none">
    <component :is="picker" v-if="picker" :locale="dateLocale()" v-bind="$attrs" />
    <div v-else-if="failed" role="alert" class="space-y-2">
      <p class="text-xs text-destructive">{{ $t("room.calendarNotLoaded") }}</p>
      <Button variant="outline" @click="again">{{ $t("action.retry") }}</Button>
    </div>
    <p v-else class="text-xs text-muted-foreground">{{ $t("room.loadingCalendar") }}</p>
  </div>
</template>
