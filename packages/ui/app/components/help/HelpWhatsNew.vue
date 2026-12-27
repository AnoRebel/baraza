<script setup lang="ts">
import words from "../../../../../whats-new.json";
import { upTo } from "#layers/ui/app/lib/whats-new";

/**
 * What every version brought, up to the one running.
 *
 * From the copy this was built with rather than the one a baraza serves, which
 * may be of a newer version than the page somebody has open.
 */
const { $t, $ts } = useI18n();
const { version } = useRuntimeConfig().public;
</script>

<template>
  <div class="flex-1 overflow-y-auto">
    <HelpHeader :current="$ts('help.whatsNew.title')" />

    <div class="mx-auto max-w-2xl space-y-10 px-4 pt-10 pb-16 md:px-8">
      <header>
        <h2 class="text-2xl font-semibold tracking-tight">{{ $t("help.whatsNew.title") }}</h2>
        <p class="mt-1.5 text-sm text-muted-foreground">{{ $t("help.whatsNew.description") }}</p>
      </header>
      <NewsList named :news="upTo(words, version)" />
    </div>
  </div>
</template>
