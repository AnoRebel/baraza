<script setup lang="ts">
import type { Attachment, FileGroup } from "@baraza/types";
import { Download, EyeOff, FileX, Trash2 } from "lucide-vue-next";
import { Button } from "#layers/ui/app/components/ui/button";
import { groupOf, iconFor, readableSize } from "#layers/ui/app/lib/files";

/**
 * A message's attachments, as they appear in the conversation.
 *
 * Images show their preview rather than the original — a reduced copy of a few
 * kilobytes against several megabytes, which is the difference between a
 * readable conversation and an unusable one on metered mobile data. The full
 * file is fetched only when someone asks to see it.
 */

const props = defineProps<{
  attachments: Attachment[];
  /** The conversation they are in, which may have its own say in what downloads. */
  roomId: string;
  /** What each file deleted from the message was. */
  removed?: FileGroup[];
  /** Whether to offer deleting one from the viewer. */
  mayDelete?: boolean;
}>();

const emit = defineEmits<{ remove: [attachment: Attachment] }>();

const { $t, $ts } = useI18n();

const mediaUrl = useMediaUrl();
const previewSource = usePreviewSource();
// Saved through the client, which on the desktop is the only one holding the session.
const download = useDownload();
const { covered, reveal } = useSensitiveMedia();
const { mayLoad, allow } = useMediaLoading();
const { asCopied } = useCopiedFiles();

const files = computed(() => props.attachments.map(asCopied));

const list = ref<HTMLElement | null>(null);
// Somebody else deleted the file the keyboard was on: what says so has it next.
watch(files, async () => {
  if (!list.value?.contains(document.activeElement)) return;
  await nextTick();
  if (document.activeElement !== document.body) return;
  list.value?.querySelector<HTMLElement>("[data-file-removed]")?.focus();
});

const viewing = ref<number | null>(null);

/**
 * Attachments the viewer can display, so arrows move between those only. Not
 * those still covered, which only choosing to see them uncovers.
 */
const viewable = computed(() =>
  files.value.filter((attachment) => attachment.renderable && !covered(attachment)),
);

function open(attachment: Attachment) {
  const position = viewable.value.findIndex(({ id }) => id === attachment.id);
  viewing.value = position >= 0 ? position : null;
}

/** What has arrived, which stays whatever becomes of the connection or the setting. */
const loaded = reactive(new Set<string>());
/** A covered preview is another picture from the one under it. */
const loadedAs = (attachment: Attachment) =>
  covered(attachment) ? `covered ${attachment.id}` : attachment.id;

const mayDraw = (attachment: Attachment) =>
  loaded.has(loadedAs(attachment)) || mayLoad(props.roomId, attachment.id);

/** A photo still on another baraza has no preview here until somebody opens it. */
const isElsewhere = (attachment: Attachment) =>
  attachment.held === false &&
  attachment.kind === "image" &&
  attachment.renderable &&
  !attachment.previewUrl;

/** Whether a covered attachment has something to show under its cover. */
const hasCover = (attachment: Attachment) => Boolean(attachment.previewUrl) && mayDraw(attachment);

/** Whether an attachment is drawn from something downloaded, and that has to wait. */
function waits(attachment: Attachment): boolean {
  if (isElsewhere(attachment)) return true;
  const drawn =
    attachment.animated ||
    attachment.previewUrl ||
    attachment.kind === "audio" ||
    attachment.kind === "video";
  return Boolean(drawn) && !mayDraw(attachment);
}

/** Downloads one that waited, or opens it where opening is what fetches it. */
async function ask(attachment: Attachment, event: MouseEvent) {
  allow(attachment.id);
  if (isElsewhere(attachment)) return open(attachment);
  const place = (event.currentTarget as HTMLElement).parentElement;
  await nextTick();
  // What was pressed has gone, and what took its place has the keyboard next.
  place?.querySelector<HTMLElement>("button, [tabindex]")?.focus();
}

/** The longest side of a preview, as the server makes them. */
const previewSide = 512;

/** The size an attachment will have, for drawing it before anything is known of it but this. */
function placeholderStyle({ kind, animated, previewUrl, width, height }: Attachment) {
  const known = Boolean(width && height);
  if (previewUrl || animated || kind === "image") {
    const reduced = known && !animated ? Math.min(1, previewSide / Math.max(width!, height!)) : 1;
    return {
      width: `min(${Math.round((width || 320) * reduced)}px, 20rem)`,
      aspectRatio: known ? `${width} / ${height}` : "4 / 3",
    };
  }
  // As the players are.
  return {
    width: "28rem",
    aspectRatio: kind === "video" ? (known ? `${width} / ${height}` : "16 / 9") : undefined,
  };
}

/**
 * The space a preview will occupy, so the conversation does not jump as images
 * arrive. Falls back to a modest box when the server did not record dimensions.
 */
function previewStyle(attachment: Attachment) {
  if (!attachment.width || !attachment.height) return {};

  return {
    aspectRatio: `${attachment.width} / ${attachment.height}`,
    maxWidth: "min(20rem, 100%)",
  };
}
</script>

<template>
  <div
    v-if="files.length || removed?.length"
    ref="list"
    class="mt-1.5 flex max-w-full flex-wrap items-start gap-2"
  >
    <!-- Each attachment and its own caption travel together, so several sent
         at once each carry their own line rather than sharing the message
         body — which cannot say which line describes which picture. -->
    <div
      v-for="attachment in files"
      :key="attachment.id"
      class="flex max-w-full flex-col gap-1"
      @load.capture="loaded.add(loadedAs(attachment))"
      @loadedmetadata.capture="loaded.add(loadedAs(attachment))"
    >
      <!-- Media somebody marked sensitive, covered until this viewer asks for
           it. The file is still fetchable by anybody who may read the room:
           this is about not showing somebody something they did not ask to
           see, not about who may see it. -->
      <button
        v-if="covered(attachment)"
        type="button"
        class="group/cover relative max-w-full overflow-hidden rounded-lg border border-dashed bg-surface-sunken transition hover:border-border-strong"
        :class="!hasCover(attachment) && 'min-h-28 min-w-44'"
        :style="hasCover(attachment) ? previewStyle(attachment) : placeholderStyle(attachment)"
        @click="reveal(attachment)"
      >
        <!--
          What arrives here is already obscured by the server: the image
          reduced to a handful of pixels and scaled back up, with the detail
          averaged away rather than hidden. The CSS blur on top is presentation
          — it softens the blocks into something that looks deliberate — and
          removing it in the developer tools reveals only the placeholder,
          because the detail was never sent.

          scale-110 hides the transparent edge a blur leaves at the border of
          its own element.
        -->
        <img
          v-if="hasCover(attachment)"
          loading="lazy"
          :src="previewSource(attachment, true)"
          alt=""
          aria-hidden="true"
          decoding="async"
          class="size-full scale-110 object-cover blur-md"
        />

        <span
          class="absolute inset-0 flex flex-col items-center justify-center gap-1.5 bg-background/45 px-4 text-center"
        >
          <!-- shrink-0: the label is a flex column inside a box whose height
               comes from the image's aspect ratio, so without it the icon is
               the child squeezed to nothing. -->
          <EyeOff class="size-5 shrink-0 drop-shadow" />
          <span class="text-xs font-medium drop-shadow">{{
            $t("attachment.markedSensitive")
          }}</span>
          <span class="text-[0.6875rem] opacity-80 drop-shadow">
            {{ $t("attachment.clickToShow") }}
          </span>
        </span>
      </button>

      <MediaPlaceholder
        v-else-if="waits(attachment)"
        :name="attachment.filename"
        :size="attachment.size"
        :icon="iconFor(attachment)"
        :style="placeholderStyle(attachment)"
        @click="ask(attachment, $event)"
      />

      <template v-else>
        <!-- An animation, played where it sits. It has no still preview by
           design: a thumbnail is a frozen first frame, and showing that in
           place of the animation removes the only thing about a GIF that
           matters. -->
        <button
          v-if="attachment.animated"
          type="button"
          class="group/att relative overflow-hidden rounded-lg border bg-surface-sunken transition hover:border-border-strong"
          :style="previewStyle(attachment)"
          :title="attachment.filename"
          @click="open(attachment)"
        >
          <img
            loading="lazy"
            :src="mediaUrl(attachment.url)"
            :alt="attachment.caption || attachment.filename"
            decoding="async"
            class="size-full object-cover"
          />
          <!-- Said plainly, because an animation that has not started loading
             looks like a still image that failed to load. -->
          <span
            class="absolute top-1 left-1 rounded bg-black/60 px-1 py-0.5 text-[0.5625rem] font-semibold tracking-wide text-white uppercase"
          >
            GIF
          </span>
        </button>

        <!-- An image with a preview: shown, and opened at full size on demand. -->
        <button
          v-else-if="attachment.previewUrl"
          type="button"
          class="group/att relative overflow-hidden rounded-lg border bg-surface-sunken transition hover:border-border-strong"
          :style="previewStyle(attachment)"
          :title="attachment.filename"
          @click="open(attachment)"
        >
          <img
            loading="lazy"
            :src="previewSource(attachment)"
            :alt="attachment.filename"
            decoding="async"
            class="size-full object-cover"
          />
          <span
            class="absolute inset-x-0 bottom-0 truncate bg-gradient-to-t from-black/70 to-transparent px-2 pt-6 pb-1.5 text-left text-[0.6875rem] text-white opacity-0 transition-opacity group-hover/att:opacity-100"
          >
            {{ attachment.filename }}
          </span>
        </button>

        <!-- Audio and video play where they sit, so listening to a voice note or
           watching a screen recording does not take over the conversation.
           Enlarging is offered for when the detail matters more. -->
        <AudioPlayer
          v-else-if="attachment.kind === 'audio'"
          :src="mediaUrl(attachment.url)"
          :title="attachment.filename"
          expandable
          @expand="open(attachment)"
        />

        <VideoClip
          v-else-if="attachment.kind === 'video'"
          :src="mediaUrl(attachment.url)"
          :title="attachment.filename"
          :width="attachment.width"
          :height="attachment.height"
          expandable
          @expand="open(attachment)"
        />

        <!-- A document or text file: opened in the viewer, where there is room
           to read it. -->
        <button
          v-else-if="attachment.renderable"
          type="button"
          class="flex items-center gap-2.5 rounded-lg border bg-surface px-3 py-2 text-left transition hover:border-border-strong hover:bg-accent"
          @click="open(attachment)"
        >
          <span class="grid size-8 shrink-0 place-items-center rounded-md bg-primary/12">
            <component :is="iconFor(attachment)" class="size-4 text-primary" />
          </span>
          <span class="min-w-0">
            <span class="block max-w-52 truncate text-sm font-medium">
              {{ attachment.filename }}
            </span>
            <span class="block text-xs text-muted-foreground">
              {{ readableSize(attachment.size) }}
            </span>
          </span>
        </button>

        <!-- Everything else: name, size and type, with a download. Never an
           error and never an empty frame. -->
        <a
          v-else
          :href="mediaUrl(attachment.url)"
          :download="attachment.filename"
          @click.prevent="download(attachment.url, attachment.filename)"
          class="flex items-center gap-2.5 rounded-lg border bg-surface px-3 py-2 transition hover:border-border-strong hover:bg-accent"
        >
          <span class="grid size-8 shrink-0 place-items-center rounded-md bg-muted">
            <component :is="iconFor(attachment)" class="size-4 text-muted-foreground" />
          </span>
          <span class="min-w-0">
            <span class="block max-w-52 truncate text-sm font-medium">
              {{ attachment.filename }}
            </span>
            <span class="block text-xs text-muted-foreground">
              {{ readableSize(attachment.size) }}
            </span>
          </span>
          <Download class="size-3.5 shrink-0 text-muted-foreground" />
        </a>
      </template>

      <!-- The caption stays visible under a covered attachment: it is the
           sender's own words about what they sent, and it is often the thing
           that tells a viewer whether to uncover it. -->
      <p
        v-if="attachment.caption"
        class="w-fit max-w-full text-xs text-muted-foreground"
        data-on-ground
      >
        {{ attachment.caption }}
      </p>
    </div>

    <!-- In the file's place, so that what was said about it still makes sense. -->
    <p
      v-for="(group, index) in removed"
      :key="index"
      tabindex="-1"
      data-file-removed
      class="flex items-center gap-2 rounded-lg border border-dashed px-3 py-2 text-xs text-muted-foreground focus-visible:ring-2 focus-visible:ring-ring focus-visible:outline-none"
    >
      <FileX class="size-3.5 shrink-0" aria-hidden="true" />
      {{ $t(`files.removed.${group}`) }}
    </p>

    <AttachmentViewer
      v-if="viewing !== null"
      :attachments="viewable"
      :start-at="viewing"
      :room-id="roomId"
      @close="viewing = null"
    >
      <template v-if="mayDelete" #actions="{ attachment }">
        <Button
          variant="ghost"
          size="icon"
          class="size-11 text-white/80 hover:not-disabled:bg-white/10 hover:not-disabled:text-white"
          :label="$ts(`files.delete.${groupOf(attachment)}`)"
          @click="emit('remove', attachment)"
        >
          <Trash2 class="size-4" aria-hidden="true" />
        </Button>
      </template>
    </AttachmentViewer>
  </div>
</template>
