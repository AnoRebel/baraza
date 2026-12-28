<script setup lang="ts">
import { Events } from "@wailsio/runtime";

import { Button } from "#layers/ui/app/components/ui/button";
import { MoreDetails } from "#layers/ui/app/components/ui/details";
import { menuEvents } from "~/lib/menu-events";

/**
 * Asks about a new version, wherever somebody is.
 *
 * Go decides when there is something to ask, and says so. The window then waits
 * by itself for a moment when it interrupts nobody.
 */
const { $t, $ts } = useI18n();
const { state, step, refresh, download, install, later, skip, releasePage } = useUpdates();

const offered = computed(() => (state.value?.offer && state.value.available) || undefined);

/** What went wrong with the last thing pressed here, and not with a check. */
const failure = ref<{ what: string; why: string }>();

/*
 * Another version may take the place of the one being read. Nothing can be
 * pressed for a second then: a press already on its way was about the other.
 */
const changed = ref(false);
let settled: ReturnType<typeof setTimeout> | undefined;
watch(offered, (now, before) => {
  failure.value = undefined;
  clearTimeout(settled);
  changed.value = Boolean(now && before);
  if (changed.value) settled = setTimeout(() => (changed.value = false), 1_000);
});

onMounted(() => {
  // One may have been offered before the page was there to hear of it.
  void refresh();
  const stop = Events.On(menuEvents.updateOffered, () => void refresh());
  onBeforeUnmount(() => {
    stop();
    clearTimeout(settled);
  });
});

async function run(go: () => Promise<string | undefined>, what: string) {
  const version = offered.value;
  failure.value = undefined;
  const why = await go();
  if (why && offered.value === version) failure.value = { what, why };
}
</script>

<template>
  <!-- Escape is too easily pressed to put away a download being watched. The
       button for it does, and the download goes on. -->
  <UpdateNews
    v-if="state && offered"
    :version="offered"
    :news="state.news"
    :busy="step !== null || changed"
    :more="releasePage(offered)"
    @later="step || changed || later(offered)"
  >
    <template #progress>
      <UpdateProgress />
      <div v-if="failure" role="alert">
        <p class="text-sm text-destructive">{{ $t(failure.what) }}</p>
        <MoreDetails :label="$ts('desktop.updates.whatWentWrong')">{{ failure.why }}</MoreDetails>
      </div>
      <p v-if="!state.selfUpdate" class="text-xs text-muted-foreground">
        {{ $t("desktop.updates.byHand") }}
      </p>
    </template>
    <template #buttons>
      <Button v-if="!step" variant="ghost" :disabled="changed" @click="skip(offered)">
        {{ $t("desktop.updates.skip") }}
      </Button>
      <Button
        variant="outline"
        :disabled="step === 'installing' || changed"
        @click="later(offered)"
      >
        {{ $t("update.later") }}
      </Button>

      <a
        v-if="!state.selfUpdate"
        class="btn btn-primary"
        :href="releasePage(offered)"
        target="_blank"
        rel="noreferrer"
      >
        {{ $t("desktop.updates.openDownloadPage") }}
      </a>
      <Button
        v-else-if="state.ready"
        :disabled="step !== null || changed"
        @click="run(install, 'desktop.updates.installFailed')"
      >
        {{ $t("desktop.updates.restartAndUpdate") }}
      </Button>
      <Button
        v-else
        :disabled="step !== null || changed"
        @click="run(download, 'desktop.updates.downloadFailed')"
      >
        {{ $t("desktop.updates.updateNow") }}
      </Button>
    </template>
  </UpdateNews>
</template>
