<script setup lang="ts">
import type { FilesRemoved, StoredFile, StoredFilePage } from "@baraza/types";
import { CornerUpLeft } from "lucide-vue-next";
import { Button } from "#layers/ui/app/components/ui/button";
import { Checkbox } from "#layers/ui/app/components/ui/checkbox";
import { InfoTip } from "#layers/ui/app/components/ui/info";
import { Select } from "#layers/ui/app/components/ui/select";
import { Textarea } from "#layers/ui/app/components/ui/textarea";
import { dayOfMonth, fully } from "#layers/ui/app/lib/dates";
import { groupOf, readableSize, toldApart } from "#layers/ui/app/lib/files";
import { nameAt } from "#layers/ui/app/lib/names";

/**
 * One conversation's files, or one person's, for whoever looks after the
 * baraza's storage.
 *
 * What they may not see is listed with its size, type, date and sender, which
 * is enough to decide what goes. The server leaves the rest out of its answer;
 * nothing is hidden here.
 */
const props = defineProps<{ by: StorageBy; of: string }>();
const emit = defineEmits<{
  /** Some were removed, so what the storage holds has changed. */
  removed: [];
  /** What the conversation or the person is called, for a page opened here. */
  named: [name: string];
}>();

const { $t, $ts, $getLocale, $localeRoute: localeRoute } = useI18n();
const api = useApi();
const router = useRouter();
const { can } = useAuth();
const { say } = useNotice();
const { note } = useRemovedFiles();
const { covered, reveal } = useSensitiveMedia();
const { whyNot, isFinal } = useFileRefusal();
const nameOfPlace = useStorageName();

const sort = ref<"size" | "newest">("size");
const orders = [
  { value: "size" as const, label: $ts("files.mine.largest") },
  { value: "newest" as const, label: $ts("files.mine.newest") },
];
const path = computed(() => `/api/admin/storage/files?${props.by}=${encodeURIComponent(props.of)}`);
const list = useFiles<StoredFilePage>(path, sort);
const { files, group, loading, failure, done } = list;
const empty = computed(() => done.value && !loading.value && !failure.value && !files.value.length);

watch(files, ([file]) => {
  if (file) emit("named", props.by === "person" ? sender(file) : nameOfPlace(file.conversation));
});

/** What a screen reader is told when the list changes. */
const announcement = computed(() => {
  if (loading.value || failure.value || empty.value) return "";
  return $ts("files.shown", {
    type: $ts(`files.type.${group.value ?? "all"}`),
    count: files.value.length,
  });
});

const mayRemove = computed(() => can("message.delete.any"));
const { selected, chosen, choose } = useFileSelection(files, [path, sort, group]);

const typeOf = (file: StoredFile) => $ts(`files.mine.${groupOf(file)}`);
const sender = (file: StoredFile) => file.senderName || nameAt(file.sender);
/** Whatever of the two the page is not already about. */
const beside = (file: StoredFile) =>
  props.by === "person" ? nameOfPlace(file.conversation) : sender(file);

/** Tells a file from the others: by its place in the list where it has no ID. */
const keyOf = (file: StoredFile) => file.id || `at ${files.value.indexOf(file)}`;

/** What to call each file, told apart from others called the same. */
const names = computed(() => {
  // Those being asked about too, which leave the list as they go.
  const all = new Map([...(asking.value ?? []), ...files.value].map((file) => [keyOf(file), file]));
  return toldApart(
    [...all].map(([id, file]) => ({
      id,
      words: [
        file.hidden
          ? `${$ts("storage.nameHidden")}, ${typeOf(file)}, ${readableSize(file.size)}`
          : file.filename,
        beside(file),
        ...(file.hidden ? [] : [readableSize(file.size)]),
        fully(file.createdAt),
      ],
    })),
  );
});
const calledExactly = (file: StoredFile) => names.value.get(keyOf(file)) ?? typeOf(file);

function whyHidden({ conversation, unsent }: StoredFile) {
  if (!conversation.member) return "storage.notMember";
  return unsent ? "storage.unsent" : "storage.disappearing";
}

const viewing = ref<StoredFile | null>(null);
function open(file: StoredFile) {
  if (covered(file)) reveal(file);
  else viewing.value = file;
}

function go(file: StoredFile) {
  void router.push(
    localeRoute({
      name: "rooms-id",
      params: { id: file.conversation.id },
      query: { at: file.eventId, jump: String(Date.now()) },
    }),
  );
}

/** The files somebody is being asked about, which do not change under them. */
const asking = ref<StoredFile[] | null>(null);
const reason = ref("");
const reasonError = ref<string>();
const busy = ref(false);
/** Why nothing was removed, said in the question, which stays open. */
const failed = ref<string>();
/** Which ones stayed and why, said on the page. */
const problems = ref<string[]>([]);

const outcome = computed(() => {
  const about = asking.value ?? [];
  const bytes = about.reduce((total, { size }) => total + size, 0);
  const said = [
    // Up to: whether the same file is kept elsewhere too is not said here.
    $ts("storage.frees", { size: readableSize(bytes) }),
    $ts(about.length > 1 ? "files.mine.messagesStay" : "files.messageStays"),
  ];
  if (about.some(({ conversation }) => conversation.shared)) said.push($ts("files.othersMayKeep"));
  return said;
});

function ask() {
  problems.value = [];
  failed.value = undefined;
  reasonError.value = undefined;
  reason.value = "";
  asking.value = chosen.value;
}
watch(reason, () => (reasonError.value = undefined));

/** The most files one request may name. */
const atOnce = 100;

async function remove() {
  const about = asking.value!;
  const why = reason.value.trim();
  if (!why) {
    reasonError.value = $ts("storage.reasonNeeded");
    document.getElementById("storage-reason")?.focus();
    return;
  }

  busy.value = true;
  failed.value = undefined;
  let freed = 0;
  let removed = 0;
  const gone: string[] = [];
  const refused: { file: StoredFile; name: string; code: string }[] = [];
  let problem: unknown;
  for (let from = 0; from < about.length && !problem; from += atOnce) {
    const some = about.slice(from, from + atOnce);
    try {
      const answer = await api.post<FilesRemoved>("/api/admin/storage/remove", {
        ids: some.map(({ id }) => id),
        reason: why,
      });
      const codes = new Map(answer.refused.map(({ id, code }) => [id, code]));
      freed += answer.freedBytes;
      for (const file of some) {
        const code = codes.get(file.id);
        if (code === "file_gone") {
          gone.push(calledExactly(file));
        } else if (code) {
          refused.push({ file, name: calledExactly(file), code });
          if (isFinal(code)) choose(file, false);
          continue;
        } else {
          removed += 1;
        }
        choose(file, false);
        note({ eventId: file.eventId, attachmentId: file.id, group: groupOf(file) });
      }
    } catch (cause) {
      problem = cause;
    }
  }

  if (removed) {
    const what =
      removed === 1 && about.length === 1
        ? $ts(`files.removed.${groupOf(about[0]!)}`)
        : removed === 1
          ? $ts("files.removed.other")
          : $ts("files.mine.removed", { count: removed });
    const space = freed
      ? $ts("storage.freed", { size: readableSize(freed) })
      : $ts("storage.nothingFreed");
    say(`${what}. ${space}`);
  }
  if (removed || gone.length) emit("removed");
  problems.value = refused.map(({ name, code }) => `${name}: ${whyNot(code)}`);
  // What was wanted, though not by this: said, and by name among others.
  if (gone.length && about.length === 1) say($ts("files.alreadyGone"));
  else problems.value.push(...gone.map((name) => `${name}: ${$ts("files.alreadyGone")}`));
  // What may still be removed, and what others have removed since.
  await list.reread();
  busy.value = false;
  if (!problem) {
    asking.value = null;
    return;
  }
  // Left open on those nothing has been said of.
  const settled = new Set(refused.map(({ file }) => file.id));
  asking.value = about.filter(({ id }) => selected.value.has(id) && !settled.has(id));
  failed.value = whyNot(problem);
}

const page = ref<HTMLElement | null>(null);
// The button that asked goes with the last of what was selected.
watch(asking, async (now) => {
  if (now) return;
  await nextTick();
  if (document.activeElement === document.body) page.value?.focus({ preventScroll: true });
});
</script>

<template>
  <section
    ref="page"
    tabindex="-1"
    aria-labelledby="storage-of"
    class="outline-none"
    :aria-busy="loading"
  >
    <p v-if="!mayRemove" class="mt-2 text-sm">{{ $t("storage.mayNotRemove") }}</p>

    <div class="mt-3 flex flex-wrap items-center justify-between gap-x-3 gap-y-1">
      <FileTypeFilter v-model="group" />
      <!-- eslint-disable-next-line vuejs-accessibility/form-control-has-label -- the Select component carries its label as aria-label, which the rule cannot see inside -->
      <Select
        v-model="sort"
        :options="orders"
        :label="$ts('files.mine.sort')"
        class="h-11 w-auto min-w-36"
      />
    </div>

    <p class="sr-only" role="status">{{ announcement }}</p>

    <ul v-if="problems.length" class="mt-2 text-sm text-destructive" role="alert">
      <li v-for="problem in problems" :key="problem" class="break-words">{{ problem }}</li>
    </ul>

    <ul class="mt-2" :aria-label="$ts('files.title')">
      <li v-for="file in files" :key="keyOf(file)" class="flex items-center">
        <!-- The whole square answers a finger. -->
        <!-- eslint-disable-next-line vuejs-accessibility/label-has-for -- the box is named itself -->
        <label
          v-if="file.mayDelete"
          class="grid size-11 shrink-0 cursor-pointer place-items-center"
        >
          <Checkbox
            :model-value="selected.has(file.id)"
            :label="$ts('files.mine.select', { name: calledExactly(file) })"
            @update:model-value="(on) => choose(file, Boolean(on))"
          />
        </label>
        <span v-else-if="mayRemove" class="size-11 shrink-0" />

        <FileRow
          class="min-w-0 flex-1"
          :file="file"
          :covered="covered(file)"
          :closed="file.hidden"
          :name="
            file.hidden ? $ts('storage.nameHidden') : covered(file) ? file.filename : undefined
          "
          :room-id="file.conversation.id"
          @open="open(file)"
        >
          <template #about>
            <span v-if="mayRemove && !file.mayDelete" class="block text-xs">
              {{ $t("storage.cannotRemove") }}
            </span>
            <span v-if="covered(file)" class="block text-xs">
              {{ $t("attachment.markedSensitive") }}
            </span>
            <span class="flex text-xs text-muted-foreground">
              <span v-if="file.hidden" class="shrink-0 whitespace-pre">{{ typeOf(file) }} · </span>
              <bdi class="truncate">{{ beside(file) }}</bdi>
              <span class="shrink-0 whitespace-pre">
                · {{ dayOfMonth(file.createdAt, $getLocale()) }}</span
              >
            </span>
          </template>
          <template #size>
            <span class="block text-right">{{ readableSize(file.size) }}</span>
            <span v-if="covered(file)" class="block">{{ $t("attachment.clickToShow") }}</span>
          </template>
          <template #actions>
            <!-- As wide with nothing in it, so that the sizes line up. -->
            <span class="flex w-11 shrink-0 sm:w-44">
              <InfoTip
                v-if="file.hidden"
                :label="`${$ts('storage.whyHidden')}: ${calledExactly(file)}`"
              >
                {{ $t(whyHidden(file)) }}
              </InfoTip>
              <Button
                v-else-if="file.eventId"
                variant="ghost"
                class="h-11 max-sm:w-11"
                :label="`${$ts('files.goToMessage')}: ${calledExactly(file)}`"
                @click="go(file)"
              >
                <CornerUpLeft class="size-4" aria-hidden="true" />
                <span class="max-sm:hidden">{{ $t("files.goToMessage") }}</span>
              </Button>
            </span>
          </template>
        </FileRow>
      </li>
    </ul>

    <FileListEnd
      :loading="loading"
      :failure="failure"
      :started="files.length > 0"
      :empty="empty ? $ts(group ? `files.empty.${group}` : 'storage.empty') : undefined"
      @more="list.more()"
      @retry="list.reread()"
    />
    <SelectedFiles :count="chosen.length" @remove="ask" />

    <AttachmentViewer
      v-if="viewing"
      :attachments="[viewing]"
      :room-id="viewing.conversation.id"
      @close="viewing = null"
    />

    <ConfirmDialog
      v-if="asking"
      :title="
        asking.length === 1
          ? $ts(`files.deleteTitle.${groupOf(asking[0]!)}`)
          : $ts('files.mine.deleteTitle', { count: asking.length })
      "
      :confirm-label="$ts('action.delete')"
      :outcome="outcome"
      :busy="busy"
      :error="failed"
      @cancel="busy || (asking = null)"
      @confirm="remove"
    >
      <FileNames class="mt-2" :names="asking.map(calledExactly)" />
      <label for="storage-reason" class="mt-3 mb-1 block text-sm font-medium">
        {{ $t("moderation.reason") }}
      </label>
      <Textarea
        id="storage-reason"
        v-model="reason"
        rows="2"
        maxlength="500"
        required
        :invalid="Boolean(reasonError)"
        described-by="storage-reason-about"
      />
      <p id="storage-reason-about" class="mt-1 text-xs">
        <span v-if="reasonError" class="text-destructive" role="alert">{{ reasonError }}</span>
        <span v-else class="text-muted-foreground">{{ $t("storage.reasonHint") }}</span>
      </p>
    </ConfirmDialog>
  </section>
</template>
