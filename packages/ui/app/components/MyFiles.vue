<script setup lang="ts">
import { useIntersectionObserver } from "@vueuse/core";
import type { MyFile, MyFilePage } from "@baraza/types";
import { isApiError } from "@baraza/types";
import { CalendarClock, CalendarDays, CornerUpLeft, Folder, Trash2 } from "lucide-vue-next";
import { Button } from "#layers/ui/app/components/ui/button";
import { Checkbox } from "#layers/ui/app/components/ui/checkbox";
import { MoreDetails } from "#layers/ui/app/components/ui/details";
import { Select } from "#layers/ui/app/components/ui/select";
import { Skeleton } from "#layers/ui/app/components/ui/skeleton";
import { Spinner } from "#layers/ui/app/components/ui/spinner";
import { dayOfMonth, fully } from "#layers/ui/app/lib/dates";
import { groupOf, readableSize, spaceFreed, toldApart } from "#layers/ui/app/lib/files";
import { nameOf } from "#layers/ui/app/lib/names";
import { otherParticipants } from "#layers/ui/app/lib/sidebar";

/**
 * Everything of somebody's own that takes up their space, wherever they shared
 * it, for whoever is running out and wants to know what can go.
 *
 * An event's cover and a file waiting on a scheduled message are listed so that
 * the list adds up, and are changed where they are used rather than here.
 */
const { $t, $ts, $getLocale, $localeRoute: localeRoute } = useI18n();
const api = useApi();
const router = useRouter();
const { user } = useAuth();
const { say } = useNotice();
const { note } = useRemovedFiles();
const { covered, reveal } = useSensitiveMedia();
const { whyNot, isFinal } = useFileRefusal();
const scheduled = useScheduled();

const sort = ref<"size" | "newest">("size");
const orders = [
  { value: "size" as const, label: $ts("files.mine.largest") },
  { value: "newest" as const, label: $ts("files.mine.newest") },
];
const list = useFiles<MyFilePage>(ref("/api/me/files"), sort);
const { files, latest, group, loading, failure, done } = list;
const empty = computed(() => done.value && !loading.value && !failure.value && !files.value.length);

// Reads on by itself while the end of the list is in sight.
const end = ref<HTMLElement | null>(null);
const endInSight = ref(false);
useIntersectionObserver(end, (entries) => (endInSight.value = entries.at(-1)!.isIntersecting));
watch([endInSight, loading], () => {
  if (endInSight.value && !loading.value && !failure.value) void list.more();
});

/** How much of the limit is used, out of a hundred; null without a limit. */
const share = computed(() =>
  latest.value?.limit ? Math.min(100, (latest.value.used / latest.value.limit) * 100) : null,
);

/** What a screen reader is told when the list changes. */
const announcement = computed(() => {
  if (loading.value || failure.value || empty.value) return "";
  return $ts("files.shown", {
    type: $ts(`files.type.${group.value ?? "all"}`),
    count: files.value.length,
  });
});

/**
 * What a file is called here. Marked sensitive or not: whoever uploaded it has
 * to know which one it is. Only its type, where its name is kept back.
 */
function called(file: MyFile): string {
  return file.state === "disappearing" ? $ts(`files.mine.${groupOf(file)}`) : file.filename;
}

/** The same, told apart from others called the same. */
const names = computed(() => {
  // Those being asked about too, which leave the list one by one.
  const all = new Map([...(asking.value ?? []), ...files.value].map((file) => [file.id, file]));
  return toldApart(
    [...all.values()].map((file) => ({
      id: file.id,
      words:
        file.state === "disappearing"
          ? [`${called(file)}, ${readableSize(file.size)}`, where(file), fully(file.createdAt)]
          : [called(file), where(file), readableSize(file.size), fully(file.createdAt)],
    })),
  );
});
const calledExactly = (file: MyFile) => names.value.get(file.id) ?? called(file);

function where({ room }: MyFile): string {
  if (!room) return $ts("files.mine.left");
  if (room.kind === "direct") {
    return otherParticipants(room, user.value ? nameOf(user.value) : undefined).join(", ");
  }
  return room.kind === "channel" ? `#${room.name}` : room.name;
}

const mayOpen = (file: MyFile) => file.state !== "disappearing" && Boolean(file.room?.member);

const viewing = ref<MyFile | null>(null);
function open(file: MyFile) {
  if (covered(file)) reveal(file);
  else viewing.value = file;
}

function go(file: MyFile) {
  void router.push(
    localeRoute({
      name: "rooms-id",
      params: { id: file.room!.id },
      query: { at: file.eventId, jump: String(Date.now()) },
    }),
  );
}

// Changed there, a file may no longer be waiting, or be anybody's.
watch(
  () => scheduled.showing.value.open,
  (showing) => !showing && void list.reread(),
);

/** The files picked out, by ID. */
const selected = ref(new Set<string>());
const chosen = computed(() =>
  files.value.filter((file) => file.mayDelete && selected.value.has(file.id)),
);
// What is no longer on the screen is not to be deleted from it.
watch([sort, group], () => (selected.value = new Set()));

function choose(file: MyFile, on: boolean) {
  const next = new Set(selected.value);
  if (on) next.add(file.id);
  else next.delete(file.id);
  selected.value = next;
}

/** The files somebody is being asked about, which do not change under them. */
const asking = ref<MyFile[] | null>(null);
const busy = ref(false);
/** Which one is being deleted, counted from one. */
const at = ref(0);
/** What went wrong last time, said in the question or, once that closed, here. */
const problems = ref<string[]>([]);

const freed = computed(() => spaceFreed(asking.value ?? []));
const outcome = computed(() => {
  const about = asking.value ?? [];
  const several = about.length > 1;
  const said: string[] = [];
  if (freed.value.bytes) {
    said.push($ts("files.mine.frees", { size: readableSize(freed.value.bytes) }));
  }
  if (freed.value.copiesStay) {
    said.push($ts(several ? "files.mine.someCopiesStay" : "files.sentMoreThanOnce"));
  }
  if (about.some(({ state }) => state !== "unsent")) {
    said.push($ts(several ? "files.mine.messagesStay" : "files.messageStays"));
  }
  if (about.some(({ shared }) => shared)) said.push($ts("files.othersMayKeep"));
  return said;
});

function ask() {
  problems.value = [];
  asking.value = chosen.value;
}

/** Closes the question, which also leaves what has not been deleted yet alone. */
function stop() {
  asking.value = null;
}
let here = true;
onBeforeUnmount(() => {
  here = false;
  stop();
});

async function remove() {
  const about = asking.value!;
  const failed: { file: MyFile; name: string; why: unknown }[] = [];
  let removed = 0;
  busy.value = true;
  problems.value = [];
  for (const [index, file] of about.entries()) {
    if (asking.value !== about) break;
    at.value = index + 1;
    try {
      await api.delete(`/api/attachments/${file.id}`);
    } catch (cause) {
      // Not found is gone already, which is what was wanted.
      if (!isApiError(cause) || cause.code !== "not-found") {
        failed.push({ file, name: calledExactly(file), why: cause });
        continue;
      }
    }
    removed += 1;
    choose(file, false);
    note({ eventId: file.eventId, attachmentId: file.id, group: groupOf(file) });
  }

  if (!failed.length) {
    if (asking.value === about) asking.value = null;
    if (removed === 1) say($ts(`files.removed.${groupOf(about[0]!)}`));
    else if (removed) say($ts("files.mine.removed", { count: removed }));
  }
  // The space used, and how many copies are left of what remains, which a
  // question still open is about too; and what may still be deleted at all.
  await list.reread();
  busy.value = false;
  if (!failed.length) return;

  const now = new Map(files.value.map((file) => [file.id, file]));
  const said: string[] = [];
  const again: MyFile[] = [];
  for (const { file, name, why } of failed) {
    const still = now.get(file.id);
    if (still?.mayDelete && !isFinal(why)) {
      again.push(still);
      continue;
    }
    choose(file, false);
    // Gone after all, whatever was answered.
    if (!still && !isFinal(why)) continue;
    const reason = whyNot(still?.state === "scheduled" ? "file_scheduled" : why);
    said.push(about.length === 1 ? reason : `${name}: ${reason}`);
  }
  if (again.length && about.length === 1) said.push(whyNot(failed[0]!.why));
  else if (again.length === 1) said.push($ts("files.mine.failedOne"));
  else if (again.length) said.push($ts("files.mine.failedMany", { count: again.length }));

  // Left, or asking about others by now.
  if (!here || (asking.value && asking.value !== about)) {
    if (said.length) say(said[0]!);
    return;
  }
  problems.value = said;
  // Left open on those that can be tried again.
  if (asking.value === about) asking.value = again.length ? again : null;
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
    aria-labelledby="my-files"
    class="outline-none"
    :aria-busy="loading"
  >
    <h2 id="my-files" class="flex items-center gap-1.5 text-sm font-semibold">
      <Folder class="size-4" aria-hidden="true" />
      {{ $t("files.mine.title") }}
    </h2>
    <p class="mt-1 text-xs text-muted-foreground">{{ $t("files.mine.hint") }}</p>

    <div v-if="latest" class="mt-4 space-y-1.5 text-sm" data-space-used>
      <p class="font-medium">
        {{
          latest.limit
            ? $t("attachment.quotaUsed", {
                used: readableSize(latest.used),
                quota: readableSize(latest.limit),
              })
            : $t("files.mine.used", { used: readableSize(latest.used) })
        }}
      </p>
      <!-- Says nothing the line above does not. -->
      <div
        v-if="share !== null"
        class="h-2 overflow-hidden rounded-full bg-muted"
        aria-hidden="true"
      >
        <div
          class="h-full rounded-full"
          :class="share >= 90 ? 'bg-destructive' : 'bg-primary'"
          :style="{ width: `${share}%` }"
        />
      </div>
      <p v-if="latest.uploading.count" class="text-xs text-muted-foreground">
        {{
          latest.uploading.count === 1
            ? $t("files.mine.uploadingOne", { size: readableSize(latest.uploading.bytes) })
            : $t("files.mine.uploadingMany", {
                count: latest.uploading.count,
                size: readableSize(latest.uploading.bytes),
              })
        }}
      </p>
    </div>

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

    <ul v-if="problems.length && !asking" class="mt-2 text-sm text-destructive" role="alert">
      <li v-for="problem in problems" :key="problem" class="break-words">{{ problem }}</li>
    </ul>

    <ul class="mt-2">
      <li v-for="file in files" :key="file.id" class="flex items-center">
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
        <span v-else class="size-11 shrink-0" />

        <FileRow
          class="min-w-0 flex-1"
          :file="file"
          :covered="covered(file)"
          :closed="!mayOpen(file)"
          :name="covered(file) || file.state === 'disappearing' ? called(file) : undefined"
          :room-id="file.room?.id"
          @open="open(file)"
        >
          <template #about>
            <span v-if="file.state !== 'sent'" class="block text-xs">
              {{ $t(`files.mine.${file.state}`) }}
            </span>
            <span v-if="covered(file)" class="block text-xs">
              {{ $t("attachment.markedSensitive") }}
            </span>
            <span class="flex text-xs text-muted-foreground">
              <bdi class="truncate">{{ where(file) }}</bdi>
              <span class="shrink-0 whitespace-pre">
                · {{ dayOfMonth(file.createdAt, $getLocale()) }}</span
              >
            </span>
          </template>
          <template #size>
            <span class="block text-right">{{ readableSize(file.size) }}</span>
            <span v-if="covered(file) && mayOpen(file)" class="block">
              {{ $t("attachment.clickToShow") }}
            </span>
          </template>
          <template #actions>
            <!-- As wide with nothing in it, so that the sizes line up. -->
            <span class="flex w-11 shrink-0 sm:w-44">
              <Button
                v-if="file.state === 'scheduled'"
                variant="ghost"
                class="h-11 max-sm:w-11"
                :label="`${$ts('scheduled.view')}: ${calledExactly(file)}`"
                @click="scheduled.open(file.room?.id)"
              >
                <CalendarClock class="size-4" aria-hidden="true" />
                <span class="max-sm:hidden">{{ $t("scheduled.view") }}</span>
              </Button>
              <NuxtLink
                v-else-if="file.state === 'cover' && file.room"
                :to="localeRoute({ name: 'events-id', params: { id: file.room.id } })"
                class="btn btn-ghost h-11 max-sm:w-11"
                :aria-label="`${$ts('files.mine.openEvent')}: ${file.room.name}`"
              >
                <CalendarDays class="size-4" aria-hidden="true" />
                <span class="max-sm:hidden">{{ $t("files.mine.openEvent") }}</span>
              </NuxtLink>
              <Button
                v-else-if="file.eventId && file.room?.member"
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

    <div v-if="loading && !files.length" class="space-y-2">
      <Skeleton v-for="n in 5" :key="n" class="h-12 rounded-lg" />
    </div>
    <div v-else-if="loading" class="grid place-items-center py-3"><Spinner /></div>

    <div v-else-if="failure" class="space-y-2 py-4 text-sm">
      <p role="alert">{{ $t("files.couldNotLoad") }}</p>
      <Button variant="outline" class="h-11 px-4" @click="list.reread()">
        {{ $t("action.retry") }}
      </Button>
      <MoreDetails>{{ failure }}</MoreDetails>
    </div>

    <p v-else-if="empty" class="py-10 text-center text-sm" role="status">
      {{ $t(group ? `files.empty.${group}` : "files.mine.empty") }}
    </p>
    <div ref="end" class="h-px" />

    <!-- Always there, so that a screen reader hears it change. -->
    <div class="sticky bottom-0 z-10">
      <div
        class="flex items-center justify-between gap-3"
        :class="chosen.length ? 'mb-2 rounded-lg border bg-surface-raised px-3 py-2 shadow-lg' : ''"
      >
        <p class="text-sm font-medium" role="status">
          <template v-if="chosen.length">
            {{
              chosen.length === 1
                ? $t("files.mine.selectedOne")
                : $t("files.mine.selectedMany", { count: chosen.length })
            }}
          </template>
        </p>
        <Button v-if="chosen.length" variant="danger" class="h-11 px-4" @click="ask">
          <Trash2 class="size-4" aria-hidden="true" />
          {{ $t("action.delete") }}
        </Button>
      </div>
    </div>

    <AttachmentViewer
      v-if="viewing"
      :attachments="[viewing]"
      :room-id="viewing.room?.id"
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
      :busy="busy"
      @cancel="stop"
      @confirm="remove"
    >
      <FileNames :names="asking.map(calledExactly)" />
      <div class="mt-2 space-y-1 text-sm">
        <p v-for="line in outcome" :key="line">{{ line }}</p>
        <p v-if="busy && asking.length > 1" role="status">
          {{ $t("files.mine.deleting", { done: at, count: asking.length }) }}
        </p>
        <div v-if="problems.length" class="text-destructive" role="alert">
          <p v-for="problem in problems" :key="problem" class="break-words">{{ problem }}</p>
        </div>
      </div>
    </ConfirmDialog>
  </section>
</template>
