<script setup lang="ts">
import { useInfiniteScroll, useResizeObserver } from "@vueuse/core";
import type { Attachment, Message, SharedFile } from "@baraza/types";
import { Files, X } from "lucide-vue-next";
import FileRow from "#layers/ui/app/components/FileRow.vue";
import FileTile from "#layers/ui/app/components/FileTile.vue";
import { Button } from "#layers/ui/app/components/ui/button";
import { InfoTip } from "#layers/ui/app/components/ui/info";
import { MoreDetails } from "#layers/ui/app/components/ui/details";
import { Skeleton } from "#layers/ui/app/components/ui/skeleton";
import { Spinner } from "#layers/ui/app/components/ui/spinner";
import { byMonth, inRuns } from "#layers/ui/app/lib/files";
import { readFailure } from "#layers/ui/app/lib/reachability";
import { isTyping } from "#layers/ui/app/lib/shortcuts";

/**
 * The media and files shared in a conversation, opened beside it.
 *
 * What is listed is the server's to say. The conversation passes on what it
 * hears: a message with files has the newest page read again, and a deleted
 * one takes its files with it. A message whose time runs out says nothing, so
 * whether a file's message is still there is asked before anything is done
 * with the file.
 */
const props = defineProps<{ roomId: string }>();

const emit = defineEmits<{ close: []; go: [eventId: string]; reply: [rootId: string] }>();

const { $t, $ts, $getLocale } = useI18n();
const rooms = useRooms();
const download = useDownload();
const { say } = useNotice();
const { covered, reveal } = useSensitiveMedia();

const list = useFiles(computed(() => `/api/rooms/${props.roomId}/files`));
const { files, group, loading, failure, refused, done } = list;

const months = computed(() =>
  byMonth(files.value, $getLocale()).map(({ month, files }) => ({ month, runs: inRuns(files) })),
);
const empty = computed(() => done.value && !loading.value && !failure.value && !files.value.length);

const panel = ref<HTMLElement | null>(null);
const scroller = ref<HTMLElement | null>(null);

// Reads on by itself while what is there does not fill the panel.
const { reset } = useInfiniteScroll(scroller, list.more, {
  distance: 400,
  canLoadMore: () => !loading.value && !done.value && !failure.value,
});
// Which a panel made taller may no longer be, with nothing left to scroll.
useResizeObserver(scroller, reset);

/** What a screen reader is told when the list changes. */
const announcement = computed(() => {
  if (loading.value || failure.value) return "";
  if (empty.value) return $ts(`files.empty.${group.value ?? "all"}`);
  return $ts("files.shown", {
    type: $ts(`files.type.${group.value ?? "all"}`),
    count: files.value.length,
  });
});

/** What the viewer is going through, and where it was opened. */
const viewing = ref<{ files: SharedFile[]; at: number } | null>(null);
/** The file it is showing. */
const shown = ref<SharedFile | null>(null);

function open(file: SharedFile) {
  if (covered(file)) return reveal(file);
  // Nothing covered, or the arrows would uncover it.
  const uncovered = files.value.filter((one) => !covered(one));
  viewing.value = { files: uncovered, at: uncovered.indexOf(file) };
}

function closeViewer() {
  // One from another baraza has been copied by being opened, and has a
  // preview now.
  if (viewing.value && shown.value?.held === false) void list.refresh();
  viewing.value = null;
  shown.value = null;
}

function takeAway(eventId: string) {
  list.forget(eventId);
  say($ts("room.messageGone"));
  // What had focus may have gone with it.
  void nextTick(() => {
    if (document.activeElement === document.body) panel.value?.focus();
  });
}

/** Whether a file's message can still be read; one that cannot leaves the list. */
async function stillThere(file: SharedFile): Promise<boolean> {
  try {
    const { root, replies } = await rooms.thread(props.roomId, file.eventId);
    const message = [root, ...replies].find(({ id }) => id === file.eventId);
    if (message && !hasGone(message)) return true;
  } catch (cause) {
    if (readFailure(cause) === "unreachable") {
      say($ts("error.couldNotReach"));
      return false;
    }
  }
  takeAway(file.eventId);
  return false;
}

/** Deleted, out of time, or on a timer that starts when it is read. */
function hasGone({ redacted, lifetime }: Message): boolean {
  if (redacted) return true;
  if (!lifetime) return false;
  return (
    lifetime.kind !== "after_sending" ||
    Boolean(lifetime.expiresAt && Date.parse(lifetime.expiresAt) <= Date.now())
  );
}

function check(attachment: Attachment) {
  shown.value = attachment as SharedFile;
  return stillThere(shown.value);
}

async function go(file: SharedFile) {
  closeViewer();
  if (await stillThere(file)) emit("go", file.eventId);
}

async function reply(file: SharedFile) {
  closeViewer();
  // A thread that cannot be opened is no place to be left with a reply.
  if (await stillThere(file)) emit("reply", file.threadRoot ?? file.eventId);
}

async function save(file: SharedFile) {
  if (await stillThere(file)) void download(file.url, file.filename);
}

/** Something that has just happened in the conversation. */
function receive(event: Message) {
  if (event.type === "message.deleted" && event.content.redacts) {
    if (shown.value?.eventId === event.content.redacts) {
      closeViewer();
      takeAway(event.content.redacts);
    } else {
      list.forget(event.content.redacts);
    }
  } else if (event.type === "member.removed" || event.type === "member.left") {
    // Perhaps the reader, who is told so in place of the list.
    void list.refresh();
  } else if (event.attachments?.length) {
    void list.refresh();
  }
}

defineExpose({ receive, reload: list.reload });

onMounted(() => panel.value?.focus());

/*
 * Whatever is open over the panel is what Escape closes first: the viewer, a
 * menu, the explanation beside the title.
 */
useShortcutAction("escape", (event) => {
  if (isTyping(event) || document.querySelector('[role="dialog"], [role="menu"]')) return false;
  emit("close");
});
</script>

<template>
  <aside
    ref="panel"
    tabindex="-1"
    class="relative flex w-full shrink-0 flex-col border-l bg-surface-sunken outline-none max-md:fixed max-md:inset-0 max-md:z-30 md:w-96"
    :aria-label="$ts('files.title')"
  >
    <header class="flex h-12 shrink-0 items-center border-b pr-0.5 pl-3">
      <h2 class="truncate text-sm font-semibold">{{ $t("files.title") }}</h2>
      <InfoTip :label="$ts('files.about')">{{ $t("files.notListed") }}</InfoTip>
      <Button
        variant="ghost"
        size="icon"
        class="ml-auto size-11 shrink-0"
        :label="$ts('files.close')"
        @click="emit('close')"
      >
        <X class="size-4" aria-hidden="true" />
      </Button>
    </header>

    <FileTypeFilter v-model="group" class="shrink-0 border-b px-2.5 py-1" />

    <p class="sr-only" role="status">{{ announcement }}</p>

    <div ref="scroller" class="flex-1 overflow-y-auto px-3 py-3" :aria-busy="loading">
      <section v-for="{ month, runs } in months" :key="month" class="mb-4">
        <h3 class="mb-2 text-xs font-semibold text-muted-foreground">{{ month }}</h3>
        <ul
          v-for="(run, index) in runs"
          :key="index"
          :class="run.tiles ? 'mb-2 grid grid-cols-3 gap-2' : 'mb-2'"
        >
          <li v-for="file in run.files" :key="file.id" class="min-w-0">
            <component
              :is="run.tiles ? FileTile : FileRow"
              :file="file"
              :covered="covered(file)"
              @open="open(file)"
              @go="go(file)"
              @reply="reply(file)"
              @download="save(file)"
            />
          </li>
        </ul>
      </section>

      <div v-if="loading && !files.length" class="grid grid-cols-3 gap-2">
        <Skeleton v-for="n in 6" :key="n" class="aspect-square rounded-lg" />
      </div>
      <div v-else-if="loading" class="grid place-items-center py-3"><Spinner /></div>

      <p v-else-if="refused" class="py-10 text-center text-sm" role="alert">
        {{ $t("files.notMember") }}
      </p>

      <div v-else-if="failure" class="space-y-2 py-4 text-sm">
        <p role="alert">{{ $t("files.couldNotLoad") }}</p>
        <Button variant="outline" class="h-11 px-4" @click="list.refresh()">
          {{ $t("action.retry") }}
        </Button>
        <MoreDetails>{{ failure }}</MoreDetails>
      </div>

      <div v-else-if="empty" class="grid h-full place-items-center text-center">
        <div>
          <span class="mx-auto grid size-10 place-items-center rounded-xl bg-muted">
            <Files class="size-4 text-muted-foreground" aria-hidden="true" />
          </span>
          <p class="mt-3 text-sm font-medium">{{ $t(`files.empty.${group ?? "all"}`) }}</p>
        </div>
      </div>
    </div>

    <AttachmentViewer
      v-if="viewing"
      :attachments="viewing.files"
      :start-at="viewing.at"
      :check="check"
      @close="closeViewer"
    >
      <template #actions="{ attachment }">
        <FileMenu
          :file="attachment as SharedFile"
          class="text-white/80 hover:not-disabled:bg-white/10 hover:not-disabled:text-white"
          @go="go(attachment as SharedFile)"
          @reply="reply(attachment as SharedFile)"
          @download="save(attachment as SharedFile)"
        />
      </template>
    </AttachmentViewer>
  </aside>
</template>
