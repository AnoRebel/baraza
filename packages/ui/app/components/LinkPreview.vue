<script setup lang="ts">
import type { LinkPreview } from "@baraza/types";
import { ExternalLink, Link } from "lucide-vue-next";
import MediaPlaceholder from "#layers/ui/app/components/MediaPlaceholder.vue";

/**
 * A card summarising a link someone posted.
 *
 * Nothing is shown until the server answers, and nothing is shown if it has
 * nothing to say — most links are to pages with no metadata, and a message is
 * perfectly good without a card under it. An empty or broken card would be
 * worse than none.
 */

const props = defineProps<{
  url: string;
  /** The conversation it is in, which may have its own say in what downloads. */
  roomId: string;
}>();

const { $t, $ts } = useI18n();

const preview = ref<LinkPreview | null>(null);
/**
 * The image is a URL on whatever site was linked, never something this server
 * stored, so it may simply fail. When it does the card keeps its text rather
 * than showing a broken frame.
 */
const imageFailed = ref(false);

/** Whether the picture has arrived, and so stays. */
const imageLoaded = ref(false);

const { preview: fetchPreview } = useLinkPreview();
const { offers } = useServerInfo();
const { mayLoad, allow } = useMediaLoading();

const may = computed(() => mayLoad(props.roomId, props.url));
/** Whether the server has said what there is, if anything. */
const answered = ref(false);
/** Whether somebody pressed for it, and is waiting or has been answered. */
const asked = ref(false);
/** Whether what they pressed for could not be fetched, so they may press again. */
const failed = ref(false);
let looking = false;

const placeholder = useTemplateRef<InstanceType<typeof MediaPlaceholder>>("placeholder");
const outcome = useTemplateRef<HTMLElement>("outcome");

async function look() {
  if (looking || answered.value) return;
  looking = true;
  const found = await fetchPreview(props.url);
  looking = false;
  if (found === undefined) {
    failed.value = asked.value;
    asked.value = false;
    return;
  }
  // Only from the button that goes, not from wherever the reader is by now.
  const held = placeholder.value?.$el === document.activeElement;
  preview.value = found;
  answered.value = true;
  await nextTick();
  if (held) outcome.value?.focus();
}
watch(may, (yes) => yes && void look(), { immediate: true });

function ask() {
  asked.value = true;
  failed.value = false;
  allow(props.url);
  void look();
}

/** The site's own name where it gives one, otherwise its host. */
const source = computed(() => {
  if (preview.value?.siteName) return preview.value.siteName;

  try {
    return new URL(preview.value?.url ?? props.url).hostname.replace(/^www\./, "");
  } catch {
    return "";
  }
});
</script>

<template>
  <a
    v-if="preview"
    ref="outcome"
    :href="preview.url"
    target="_blank"
    rel="noopener noreferrer"
    class="mt-1.5 flex max-w-md gap-3 overflow-hidden rounded-lg border bg-surface p-3 transition hover:border-border-strong hover:bg-accent"
  >
    <!-- Lazy, and never blocking the text: a card whose picture is slow should
         still be readable, and on metered data the words are what matter. -->
    <img
      v-if="preview.imageUrl && !imageFailed && (may || imageLoaded)"
      loading="lazy"
      referrerpolicy="no-referrer"
      :src="preview.imageUrl"
      alt=""
      decoding="async"
      class="size-16 shrink-0 rounded-md object-cover"
      @load="imageLoaded = true"
      @error="imageFailed = true"
    />

    <span class="min-w-0 flex-1">
      <span class="flex items-center gap-1.5 text-[0.6875rem] text-muted-foreground">
        <ExternalLink class="size-3 shrink-0" />
        <span class="truncate">{{ source }}</span>
      </span>

      <span v-if="preview.title" class="mt-0.5 block truncate text-sm font-medium">
        {{ preview.title }}
      </span>

      <span
        v-if="preview.description"
        class="mt-0.5 line-clamp-2 block text-xs text-muted-foreground"
      >
        {{ preview.description }}
      </span>
    </span>
  </a>

  <!-- Only where the server looks links up: elsewhere there is nothing to ask for. -->
  <template v-else-if="!answered && (asked || failed || (!may && offers('link-previews')))">
    <MediaPlaceholder
      ref="placeholder"
      class="mt-1.5 w-md"
      :name="source"
      :icon="Link"
      :action="$ts('linkPreview.show')"
      :busy="asked"
      @click="ask"
    />
    <p v-if="failed" role="alert" class="mt-1 text-xs text-muted-foreground" data-on-ground>
      {{ $t("linkPreview.couldNotGet") }}
    </p>
  </template>

  <p
    v-else-if="asked"
    ref="outcome"
    tabindex="-1"
    class="mt-1.5 text-xs text-muted-foreground"
    data-on-ground
  >
    {{ $t("attachment.nothingToShow") }}
  </p>
</template>
