<script setup lang="ts">
import type { Attachment, SharedFile } from "@baraza/types";
import { isApiError } from "@baraza/types";
import { groupOf, readableSize } from "#layers/ui/app/lib/files";
import { isOwnAddress } from "#layers/ui/app/lib/names";

/**
 * Asks before one file is deleted, and deletes it.
 *
 * The message it was sent on stays, which is the difference from deleting the
 * message and so is said. When it cannot be done this stays open to say why,
 * with the file still where it was.
 */
const props = defineProps<{
  file: Attachment;
  /** The message it is on. */
  eventId: string;
  roomId: string;
  /** Marked sensitive and not uncovered, so not named either. */
  covered?: boolean;
  /** Whether other servers have copies of what is in the conversation. */
  shared?: boolean;
}>();

const emit = defineEmits<{ cancel: []; done: [] }>();

const { $t, $ts } = useI18n();
const api = useApi();
const { user } = useAuth();
const { say } = useNotice();
const { groups, note } = useRemovedFiles();

const group = computed(() => groupOf(props.file));

/*
 * What the server says of it now. How often it was sent changes without its
 * message changing, so it is asked rather than taken from a list or a message
 * read earlier. Null where it would not say, as of a file whose message
 * disappears once read.
 */
const now = ref<SharedFile | null>();
onMounted(async () => {
  try {
    now.value = await api.get<SharedFile>(`/api/rooms/${props.roomId}/files/${props.file.id}`);
  } catch {
    now.value = null;
  }
});

const outcome = computed(() => {
  if (now.value === undefined) return "";
  // Never copied here, so there is nothing of it to free.
  if (now.value?.held === false) return $ts("files.messageStays");
  if (now.value?.copies === 1) return $ts("files.frees", { size: readableSize(now.value.size) });
  // Only of somebody's own: how often another person sent it is not said.
  if (now.value?.copies && isOwnAddress(user.value, now.value.sender)) {
    return $ts("files.sentMoreThanOnce");
  }
  return $ts("files.messageStays");
});

const busy = ref(false);
const error = ref<string>();
let open = true;
onBeforeUnmount(() => (open = false));

function finish(text: string) {
  note({ eventId: props.eventId, attachmentId: props.file.id, group: group.value });
  say(text);
}

async function remove() {
  busy.value = true;
  error.value = undefined;
  try {
    await api.delete(`/api/attachments/${props.file.id}`);
    finish($ts(`files.removed.${group.value}`));
  } catch (cause) {
    // Somebody else was first, or its message has gone.
    if (isApiError(cause) && cause.code === "not-found") return finish($ts("files.alreadyGone"));
    const why = whyNot(cause);
    if (open) error.value = why;
    else say(why);
  } finally {
    busy.value = false;
  }
}

function whyNot(cause: unknown): string {
  if (isApiError(cause)) {
    if (cause.reason === "file_scheduled") return $ts("files.deleteScheduled");
    if (cause.reason === "file_is_cover") return $ts("files.deleteCover");
    if (cause.code === "forbidden") return $ts("files.deleteRefused");
  }
  return $ts("files.deleteFailed");
}

// Deleted here, or by somebody else while this was asking.
watch(
  () => groups.has(props.file.id),
  (gone) => gone && emit("done"),
);
</script>

<template>
  <ConfirmDialog
    :title="$ts(`files.deleteTitle.${group}`)"
    :detail="covered ? $ts('attachment.markedSensitive') : file.filename"
    :confirm-label="$ts('action.delete')"
    :busy="busy"
    :error="error"
    @cancel="emit('cancel')"
    @confirm="remove"
  >
    <!-- Room for the longest of these, so that the buttons do not move from
         under a finger when the answer comes. -->
    <div class="mt-2 space-y-1 text-sm" :class="shared ? 'min-h-16' : 'min-h-10'">
      <p class="min-h-5" role="status">{{ outcome }}</p>
      <p v-if="shared">{{ $t("files.othersMayKeep") }}</p>
    </div>
  </ConfirmDialog>
</template>
