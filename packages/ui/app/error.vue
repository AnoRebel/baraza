<script setup lang="ts">
import { crashDetails } from "#layers/ui/app/lib/crash";
import { resolveLanguage } from "#layers/ui/app/lib/interface";

/**
 * What is shown when Baraza itself could not be, or for an address that leads
 * nowhere.
 *
 * It asks for nothing: what failed may be the translations, the layout or the
 * network, so its few words are here in both languages and it is part of what
 * is downloaded first. Opening again is an ordinary link for the same reason.
 */
const props = defineProps<{ error: { status?: number; message?: string; cause?: unknown } }>();

const missing = props.error.status === 404;
const swahili = language() === "sw";

/** What failed may be the preferences too, and this is the last thing there is to show. */
function language() {
  try {
    return useInterfacePreferences().language.value;
  } catch {
    return resolveLanguage("system", navigator.languages, undefined);
  }
}

const words = swahili
  ? {
      title: missing ? "Hakuna kitu kwenye anwani hii" : "Kuna hitilafu hapa",
      detail: missing
        ? "Huenda link ni ya zamani, au sehemu yake imekosekana."
        : "Baraza haikuweza kuendelea. Kuifungua upya mara nyingi husaidia.",
      open: "Fungua Baraza upya",
      more: "Maelezo zaidi",
    }
  : {
      title: missing ? "There is nothing at this address" : "Something went wrong here",
      detail: missing
        ? "The link may be old, or part of it may be missing."
        : "Baraza could not go on. Opening it again usually helps.",
      open: "Open Baraza again",
      more: "More details",
    };
const { version } = useRuntimeConfig().public;
const details = crashDetails(props.error.cause ?? props.error);

document.title = "Baraza";
document.documentElement.lang = swahili ? "sw" : "en";
const heading = useTemplateRef<HTMLElement>("heading");
onMounted(() => heading.value?.focus());
</script>

<template>
  <main class="grid min-h-dvh place-items-center bg-background p-6 text-foreground">
    <div class="w-full max-w-sm">
      <p class="text-sm font-semibold text-muted-foreground">Baraza</p>
      <h1 ref="heading" tabindex="-1" class="mt-3 text-xl font-semibold outline-none">
        {{ words.title }}
      </h1>
      <p class="mt-2 text-sm text-muted-foreground">{{ words.detail }}</p>
      <!-- A link with a load of its own, never the router's. -->
      <a href="/" class="btn btn-primary mt-5 min-h-11 px-4">{{ words.open }}</a>
      <details v-if="!missing" class="mt-4 text-xs text-muted-foreground">
        <summary class="flex min-h-11 w-fit cursor-pointer items-center rounded-md">
          {{ words.more }}
        </summary>
        <p class="break-words">{{ details }}</p>
        <p>Baraza {{ version }}</p>
      </details>
    </div>
  </main>
</template>
