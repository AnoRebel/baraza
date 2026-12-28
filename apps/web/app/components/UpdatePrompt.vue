<script setup lang="ts">
import { RefreshCw, X } from "lucide-vue-next";
import type { Component } from "vue";
import { Button } from "#layers/ui/app/components/ui/button";
import type { VersionNews } from "#layers/ui/app/lib/whats-new";

/**
 * Offers a new version, rather than applying one.
 *
 * A service worker that took over the moment it activated would reload the
 * page under whoever was typing. The waiting worker sits there until somebody
 * says yes, which is what `registerType: "prompt"` buys — and what makes it
 * worth asking rather than announcing.
 *
 * Drafts are saved as they are typed, so accepting cannot lose a half-written
 * message. That is what makes this prompt honest: it does not need to warn
 * about what it costs, because it costs nothing.
 *
 * Where the new version comes with words about what is new, they are shown in a
 * window. Where it does not, a strip says only that it is there.
 */
const { $pwa } = useNuxtApp();
const { $t, $ts } = useI18n();
const { version: running } = useRuntimeConfig().public;

const dismissed = ref(false);
const updating = ref(false);

/*
 * Shown once the worker says there is something new and until somebody
 * answers. Dismissing hides it for this visit rather than for good: the new
 * version is still waiting, and the next load offers it again.
 */
const offering = computed(() => Boolean($pwa?.needRefresh) && !dismissed.value);

const words = shallowRef<{ window: Component; news: VersionNews[] }>();
/** Whether to say it without words, once they have been looked for. */
const looked = ref(false);

watch(
  () => $pwa?.needRefresh,
  async (waiting) => {
    if (!waiting) return;
    try {
      const { UpdateNews, newsSince } = await import("~/lib/updateNews");
      const news = await newsSince(running);
      if (news.length) words.value = { window: UpdateNews, news };
    } catch {
      // Out of reach, slow, or none: the strip says it instead.
    }
    // Reloading during the very first visit can make the first worker ever look
    // like a new version. No worker runs that page, so without words nothing is
    // said: it came from the baraza itself, and so will the next load.
    looked.value = Boolean(navigator.serviceWorker.controller);
  },
  { immediate: true },
);

async function update() {
  updating.value = true;

  // The page is gone well before this. Where it is not, the old version keeps
  // working, and they can try again or put it off.
  setTimeout(() => (updating.value = false), 10_000);

  const next = $pwa?.getSWRegistration()?.waiting;
  // Reloads the page, which is why nothing may live only in memory by now.
  await $pwa?.updateServiceWorker(true);

  // On a first visit no worker runs the page yet, and so none hands over to
  // the next, which is what reloads it. One may still be waiting for another
  // tab, and until it is active a reload is answered by the one before.
  if (!navigator.serviceWorker.controller) {
    for (let tries = 0; next?.state === "installed" && tries < 30; tries++)
      await new Promise((done) => setTimeout(done, 100));
    location.reload();
  }
}

/** Not while it is being applied: the page may be about to go. */
function later() {
  if (!updating.value) dismissed.value = true;
}
</script>

<template>
  <component
    :is="words.window"
    v-if="offering && words"
    :version="words.news[0]!.version"
    :news="words.news"
    :busy="updating"
    :more="`https://github.com/AnoRebel/baraza/releases/tag/v${words.news[0]!.version}`"
    @later="later"
  >
    <template #progress>
      <p class="text-xs text-muted-foreground">{{ $t("update.typedIsKept") }}</p>
    </template>
    <template #buttons>
      <Button variant="outline" class="pointer-coarse:h-11" :disabled="updating" @click="later">
        {{ $t("update.later") }}
      </Button>
      <Button class="pointer-coarse:h-11" :disabled="updating" @click="update">
        {{ updating ? $t("update.updating") : $t("update.reloadNow") }}
      </Button>
    </template>
  </component>

  <Transition
    enter-active-class="transition duration-200 ease-out"
    enter-from-class="translate-y-2 opacity-0"
    leave-active-class="transition duration-150 ease-in"
    leave-to-class="translate-y-2 opacity-0"
  >
    <div
      v-if="offering && looked && !words"
      class="fixed inset-x-0 bottom-4 z-50 mx-auto flex w-fit max-w-[calc(100vw-2rem)] items-center gap-3 rounded-xl border bg-surface px-4 py-2.5 shadow-lg"
      role="status"
    >
      <RefreshCw class="size-4 shrink-0 text-primary" :class="updating && 'animate-spin'" />

      <p class="min-w-0 text-sm">
        {{ $t("update.ready") }}
        <span class="block text-xs text-muted-foreground">{{ $t("update.typedIsKept") }}</span>
      </p>

      <Button class="h-8" :disabled="updating" @click="update">
        {{ updating ? $t("update.updating") : $t("action.reload") }}
      </Button>

      <Button
        variant="ghost"
        class="size-8 shrink-0 p-0"
        :label="$ts('update.notNow')"
        :disabled="updating"
        @click="later"
      >
        <X class="size-3.5" />
      </Button>
    </div>
  </Transition>
</template>
