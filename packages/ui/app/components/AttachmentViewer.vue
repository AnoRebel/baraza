<script setup lang="ts">
import type { Attachment } from "@baraza/types";
import { ChevronLeft, ChevronRight, Download, FileQuestion, X } from "lucide-vue-next";
import { Spinner } from "#layers/ui/app/components/ui/spinner";
import { iconFor, readableSize } from "#layers/ui/app/lib/files";

/**
 * An attachment, shown over the conversation.
 *
 * Opened in place rather than in a new tab, so that looking at a photograph
 * does not mean losing your place in what was being said about it.
 *
 * Nothing here renders uploaded markup. Images, video and audio are handed to
 * the elements built for them, and a PDF goes into a sandboxed frame — the
 * server already serves attachments inertly, and this is the second half of
 * that: uploaded content never reaches the application's session or storage.
 */

const props = defineProps<{
  attachments: Attachment[];
  /** Which one is open, by index. */
  startAt?: number;
  /** The conversation they are in, which may have its own say in what downloads. */
  roomId?: string;
  /**
   * Whether an attachment is still there to be shown, asked before each is.
   * For a list that may have fallen behind the conversation; a message draws
   * its own files, and takes them down with itself.
   */
  check?: (attachment: Attachment) => Promise<boolean>;
  /** Saves an attachment, for whoever has something to do first. */
  save?: (attachment: Attachment) => void;
  /** Whether more are still to come: there is no total yet, and no going round. */
  partial?: boolean;
}>();

defineSlots<{ actions?: (props: { attachment: Attachment }) => unknown }>();

const emit = defineEmits<{ close: [] }>();

const { $t, $ts } = useI18n();

const mediaUrl = useMediaUrl();
// Saved through the client, which on the desktop is the only one holding the session.
const download = useDownload();
const { say } = useNotice();

// Known by what it is rather than where: the list may change around it.
const shown = ref(props.attachments[props.startAt ?? 0]?.id);
const dialog = ref<HTMLElement | null>(null);

const index = computed(() => props.attachments.findIndex(({ id }) => id === shown.value));
const current = computed<Attachment | undefined>(() => props.attachments[index.value]);
const hasSeveral = computed(() => props.attachments.length > 1);

/**
 * How a given attachment should be displayed.
 *
 * Taken from the server rather than derived from the content type here. Markdown
 * has no magic bytes and is detected as plain text, so the decision needs the
 * filename too — and making it once on the server means every client agrees.
 */
const kind = computed(() => current.value?.kind ?? "none");

const checking = ref(false);
watch(
  shown,
  async (id) => {
    if (!props.check || !current.value) return;
    checking.value = true;
    const there = await props.check(current.value);
    if (shown.value !== id) return;
    if (there) checking.value = false;
    else emit("close");
  },
  { immediate: true },
);

const { mayLoad, allow } = useMediaLoading();
const { opened } = useCopiedFiles();
// Opening one is asking for it; the arrows only pass by the others.
if (shown.value) allow(shown.value);

/** The kinds shown here from the file itself, rather than told about. */
const fetched = ["image", "video", "audio", "text", "markdown", "pdf"];
/** The one being shown, which stays if the connection or the setting changes. */
const drawn = ref<string>();
const waits = computed(() => fetched.includes(kind.value) && drawn.value !== shown.value);
watch(
  () => [shown.value, Boolean(shown.value) && mayLoad(props.roomId, shown.value!)] as const,
  ([id, may]) => {
    if (may) drawn.value = id;
    else if (drawn.value !== id) drawn.value = undefined;
  },
  { immediate: true },
);

async function ask() {
  allow(shown.value!);
  await nextTick();
  // What was pressed has gone.
  dialog.value?.focus();
}

// Taken out of the list while it was open: it has gone, or is not to be shown.
const { groups: removed } = useRemovedFiles();
watch(current, (attachment) => {
  if (attachment) return;
  const group = removed.get(shown.value!);
  if (group) say($ts(`files.removed.${group}`));
  emit("close");
});

// The arrows go when there is one left, and one of them may have the keyboard.
watch(
  hasSeveral,
  () => {
    if (document.activeElement === document.body) dialog.value?.focus();
  },
  { flush: "post" },
);

function saveCurrent() {
  if (!current.value) return;
  if (props.save) props.save(current.value);
  else void download(current.value.url, current.value.filename);
}

function step(by: 1 | -1) {
  const count = props.attachments.length;
  let to = index.value + by;
  if (to < 0 || to >= count) {
    if (props.partial) return;
    to = (to + count) % count;
  }
  shown.value = props.attachments[to]?.id;
}
const next = () => step(1);
const previous = () => step(-1);

// Keyboard is the primary way out: a viewer that can only be dismissed by
// finding a small button is a trap for anyone not using a mouse.
// A menu or a question open over it has the keys until it closes.
const whenOnTop = (action: () => void) => () => {
  const over = [...document.querySelectorAll(`[role="menu"], [role="dialog"]`)].at(-1);
  if (over === dialog.value) action();
};
onKeyStroke(
  "Escape",
  whenOnTop(() => emit("close")),
);
onKeyStroke("ArrowRight", whenOnTop(next));
onKeyStroke("ArrowLeft", whenOnTop(previous));

// Focus moves into the dialog on open and the page behind stops scrolling, so
// that the conversation does not drift while an image is being looked at. It
// goes back to whatever opened this, last of all, once any menu here has gone.
const opener = import.meta.client ? (document.activeElement as HTMLElement | null) : null;
onUnmounted(() => opener?.focus?.({ preventScroll: true }));

onMounted(() => {
  dialog.value?.focus();
  document.body.style.overflow = "hidden";
});

onBeforeUnmount(() => {
  document.body.style.overflow = "";
});
</script>

<template>
  <Teleport to="body">
    <div
      ref="dialog"
      class="fixed inset-0 z-50 flex flex-col bg-black/85 backdrop-blur-sm"
      role="dialog"
      aria-modal="true"
      :aria-label="current?.filename"
      tabindex="-1"
      @click.self="emit('close')"
    >
      <header class="flex shrink-0 items-center gap-1 px-4 py-1.5 text-white">
        <div class="min-w-0 flex-1">
          <p class="truncate text-left text-sm font-medium" dir="auto">{{ current?.filename }}</p>
          <p class="text-xs text-white/60">
            {{ readableSize(current?.size ?? 0) }}
            <span v-if="hasSeveral && !partial" class="tabular">
              · {{ $t("attachment.indexOfTotal", { index: index + 1, total: attachments.length }) }}
            </span>
          </p>
        </div>

        <a
          :href="mediaUrl(current?.url)"
          :download="current?.filename"
          @click.prevent="saveCurrent"
          class="grid size-11 place-items-center rounded-md text-white/80 transition hover:bg-white/10 hover:text-white"
          :title="$ts('attachment.download')"
          :aria-label="$ts('attachment.download')"
        >
          <Download class="size-4" />
        </a>
        <slot v-if="current" name="actions" :attachment="current" />
        <button
          type="button"
          class="grid size-11 place-items-center rounded-md text-white/80 transition hover:bg-white/10 hover:text-white"
          :aria-label="$ts('action.close')"
          @click="emit('close')"
        >
          <X class="size-4" />
        </button>
      </header>

      <div class="relative flex min-h-0 flex-1 items-center justify-center p-4">
        <!-- An arrow with nowhere to go says so and stays, since disabling the
             button somebody has just pressed takes the keyboard from it. -->
        <button
          v-if="hasSeveral"
          type="button"
          class="absolute left-2 z-10 grid size-11 place-items-center rounded-full bg-black/40 text-white transition hover:bg-black/60 aria-disabled:opacity-40"
          :aria-label="$ts('attachment.previousAttachment')"
          :aria-disabled="(partial && index === 0) || undefined"
          @click.stop="previous"
        >
          <ChevronLeft class="size-5" />
        </button>

        <Spinner v-if="checking" size="lg" class="text-white" />

        <MediaPlaceholder
          v-else-if="waits"
          :name="current!.filename"
          :size="current!.size"
          :icon="iconFor(current!)"
          class="w-64"
          @click.stop="ask"
        />

        <!-- Stopping propagation so clicking the content itself does not
             dismiss the viewer; only the backdrop does. -->
        <img
          v-else-if="kind === 'image'"
          :src="mediaUrl(current!.url)"
          :alt="current!.filename"
          :width="current!.width"
          :height="current!.height"
          class="max-h-full max-w-full rounded-lg object-contain"
          @load="roomId && opened(roomId, current!)"
          @click.stop
        />

        <VideoClip
          v-else-if="kind === 'video'"
          :src="mediaUrl(current!.url)"
          :title="current!.filename"
          autoplay
          fill
          @click.stop
        />

        <AudioPlayer
          v-else-if="kind === 'audio'"
          :src="mediaUrl(current!.url)"
          :title="current!.filename"
          @click.stop
        />

        <!-- Text and markdown are fetched and rendered here rather than handed
             to the browser as a document: the server serves attachments
             inertly so nothing interprets them, and a frame would undo that. -->
        <TextViewer
          v-else-if="kind === 'text' || kind === 'markdown'"
          :key="current!.id"
          :src="mediaUrl(current!.url)"
          :filename="current!.filename"
          :kind="kind"
          :size="current!.size"
          class="max-h-full"
          @click.stop
        />

        <!-- Sandboxed with nothing granted: a PDF renderer is a large amount
             of machinery running over a file someone else supplied. -->
        <iframe
          v-else-if="kind === 'pdf'"
          :src="mediaUrl(current!.url)"
          :title="current!.filename"
          sandbox=""
          class="h-full w-full rounded-lg bg-white"
          @click.stop
        />

        <!-- Anything unrenderable still says what it is, rather than showing a
             broken frame. -->
        <div v-else class="text-center text-white" @click.stop>
          <span class="mx-auto grid size-14 place-items-center rounded-xl bg-white/10">
            <FileQuestion class="size-6" />
          </span>
          <p class="mt-3 font-medium">{{ current?.filename }}</p>
          <p class="mt-0.5 text-sm text-white/60">
            {{ current?.contentType }} · {{ readableSize(current?.size ?? 0) }}
          </p>
          <a
            :href="mediaUrl(current?.url)"
            :download="current?.filename"
            @click.prevent="saveCurrent"
            class="btn btn-primary mt-4"
          >
            <Download class="size-3.5" />
            {{ $t("attachment.download") }}
          </a>
        </div>

        <button
          v-if="hasSeveral"
          type="button"
          class="absolute right-2 z-10 grid size-11 place-items-center rounded-full bg-black/40 text-white transition hover:bg-black/60 aria-disabled:opacity-40"
          :aria-label="$ts('attachment.nextAttachment')"
          :aria-disabled="(partial && index === attachments.length - 1) || undefined"
          @click.stop="next"
        >
          <ChevronRight class="size-5" />
        </button>
      </div>
    </div>
  </Teleport>
</template>
