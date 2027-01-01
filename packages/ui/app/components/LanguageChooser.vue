<script setup lang="ts">
import { Check, Monitor } from "lucide-vue-next";

import { Button } from "#layers/ui/app/components/ui/button";
import type { Language } from "#layers/ui/app/lib/interface";

/**
 * What the interface speaks, changed at once and kept on this device.
 *
 * Each language is written in itself, so that somebody finds their own whatever
 * the rest of the page is in. In settings it can also follow the device;
 * before anybody is signed in it is only the languages, out of the way.
 *
 * It marks what is spoken, which a choice is not until its words have come.
 */
const props = defineProps<{ settings?: boolean }>();

const { $t, $ts, $getLocale, $getLocales } = useI18n();
const { languagePreference, language } = useInterfacePreferences();
const current = computed(() =>
  props.settings && $getLocale() === language.value ? languagePreference.value : $getLocale(),
);
</script>

<template>
  <div class="flex flex-wrap gap-1.5" role="group" :aria-label="$ts('settings.language')">
    <Button
      v-if="settings"
      :variant="current === 'system' ? 'primary' : 'outline'"
      :aria-pressed="current === 'system'"
      @click="languagePreference = 'system'"
    >
      <Monitor class="size-3.5" aria-hidden="true" />
      {{ $t("settings.followMyDevice") }}
    </Button>
    <Button
      v-for="{ code, displayName } in $getLocales()"
      :key="code"
      :lang="code"
      :variant="
        settings
          ? current === code
            ? 'primary'
            : 'outline'
          : current === code
            ? 'outline'
            : 'ghost'
      "
      :aria-pressed="current === code"
      @click="languagePreference = code as Language"
    >
      <Check v-if="!settings && current === code" class="size-3.5" aria-hidden="true" />
      {{ displayName }}
    </Button>
  </div>
</template>
