<script setup lang="ts">
import type { SharedFile } from "@baraza/types";
import { EyeOff, MoreVertical, Play } from "lucide-vue-next";
import { dayOfMonth } from "#layers/ui/app/lib/dates";
import { iconFor } from "#layers/ui/app/lib/files";
import { nameAt } from "#layers/ui/app/lib/names";

/**
 * A photo or a video among others.
 *
 * Drawn from its preview, as in its message. Without one it says its name and
 * size, which is also what a file still on another baraza shows: asking for
 * any part of it would copy it here before anybody chose to open it.
 */
const props = defineProps<{
  file: SharedFile;
  covered: boolean;
  /** The conversation it is in, which may have its own say in what downloads. */
  roomId?: string;
}>();

const emit = defineEmits<{ open: []; go: []; reply: []; download: []; remove: [] }>();

const { $t, $getLocale } = useI18n();
const mediaUrl = useMediaUrl();
const previewSource = usePreviewSource();

const { mayLoad, allow } = useMediaLoading();

/** Where its picture is, if it has one here. */
const source = computed(() => {
  const { file } = props;
  if (file.held === false) return "";
  // Covered, what the server sends is already obscured, and an animation has
  // no such version.
  if (props.covered) return previewSource(file, true);
  // An animation has no still preview, so it plays here as in its message.
  return file.animated ? mediaUrl(file.url) : previewSource(file);
});
/** What has arrived, which stays whatever becomes of the connection or the setting. */
const loaded = ref<string>();
const mayDraw = computed(
  () => loaded.value === source.value || mayLoad(props.roomId, props.file.id),
);
const picture = computed(() => (mayDraw.value ? source.value : ""));

/** Downloads the picture first where that waits; what has none is fetched by opening it. */
function press() {
  if (props.covered || !source.value || mayDraw.value) emit("open");
  else allow(props.file.id);
}
</script>

<template>
  <div class="relative aspect-square">
    <button
      type="button"
      class="absolute inset-0 overflow-hidden rounded-lg border bg-surface transition-colors hover:border-border-strong focus-visible:ring-2 focus-visible:ring-ring focus-visible:outline-none"
      :title="covered ? undefined : file.filename"
      @click="press"
    >
      <template v-if="covered">
        <img
          v-if="picture"
          :src="picture"
          alt=""
          loading="lazy"
          decoding="async"
          @load="loaded = picture"
          class="size-full scale-110 object-cover blur-md"
        />
        <span
          class="absolute inset-0 flex flex-col items-center justify-center gap-0.5 bg-background/70 px-1 text-center"
        >
          <EyeOff class="size-4 shrink-0" aria-hidden="true" />
          <span class="text-[0.6875rem] leading-tight font-medium">{{
            $t("attachment.markedSensitive")
          }}</span>
          <span class="text-[0.6875rem] leading-tight">{{ $t("attachment.clickToShow") }}</span>
        </span>
      </template>

      <template v-else>
        <MediaPlaceholder
          as="span"
          class="absolute inset-0 px-2"
          :name="file.filename"
          :size="file.size"
          :icon="iconFor(file)"
          :offered="file.held === false || !mayDraw"
        />
        <!-- Over the name, which shows while the picture loads, if it cannot,
             and in place of an animation for somebody who wants no motion. -->
        <img
          v-if="picture"
          :src="picture"
          alt=""
          loading="lazy"
          decoding="async"
          @load="loaded = picture"
          class="absolute inset-0 size-full bg-surface object-cover"
          :class="file.animated && 'motion-reduce:hidden'"
        />
        <span
          v-if="picture && file.kind === 'video'"
          class="absolute inset-0 grid place-items-center"
        >
          <Play class="size-6 text-white drop-shadow" aria-hidden="true" />
        </span>
        <span
          v-if="file.animated"
          class="absolute top-1 left-1 rounded bg-black/60 px-1 py-0.5 text-[0.5625rem] font-semibold tracking-wide text-white uppercase"
        >
          GIF
        </span>
      </template>

      <span class="sr-only">
        <bdi>{{ file.senderName || nameAt(file.sender) }}</bdi
        >, {{ dayOfMonth(file.createdAt, $getLocale()) }}
      </span>
    </button>

    <FileMenu
      class="absolute top-0 right-0"
      :file="file"
      :covered="covered"
      @go="$emit('go')"
      @reply="$emit('reply')"
      @download="$emit('download')"
      @remove="$emit('remove')"
    >
      <span class="grid size-7 place-items-center rounded-full bg-black/60 text-white">
        <MoreVertical class="size-4" aria-hidden="true" />
      </span>
    </FileMenu>
  </div>
</template>
