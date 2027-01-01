<script setup lang="ts">
import { ArrowLeft, ChevronRight, ShieldAlert } from "lucide-vue-next";
import { readableSize } from "#layers/ui/app/lib/files";

/**
 * What the baraza's storage is used for: by conversation and by person, and
 * the files of whichever is chosen.
 *
 * The server decides who may read this and what it tells them. Which tab and
 * whose files are part of the address, so that going back goes back.
 */
definePageMeta({ middleware: "auth", layout: "app" });

const { $t, $ts, $localeRoute: localeRoute } = useI18n();
const route = useRoute();
const router = useRouter();
const { can } = useAuth();
const nameOfPlace = useStorageName();

useHead({ title: () => $ts("storage.title") });

const by = computed<StorageBy>(() => (route.query.by === "person" ? "person" : "conversation"));
/** Whose files are shown, or nothing for the list. */
const of = computed(() => String(route.query.of ?? ""));

const { rows, latest, loading, failure, lacking, more, reload } = useStorage(by);

const tabs = [
  { name: "conversation" as const, label: $ts("storage.conversations") },
  { name: "person" as const, label: $ts("nav.people") },
];
const to = (name: StorageBy, id?: string) =>
  localeRoute({ name: "storage", query: { by: name, of: id } });

/** Arrow keys, Home and End move between tabs, as they do in any tab list. */
function moveBetweenTabs(event: KeyboardEvent) {
  const next =
    event.key === "Home"
      ? tabs[0]
      : event.key === "End"
        ? tabs[1]
        : ["ArrowLeft", "ArrowRight"].includes(event.key)
          ? tabs.find(({ name }) => name !== by.value)
          : undefined;
  if (!next) return;
  event.preventDefault();
  void router.replace(to(next.name));
  void nextTick(() => document.getElementById(`storage-tab-${next.name}`)?.focus());
}

/** Whose files are shown, once anything has said what they are called. */
const heading = ref("");
watch(
  [of, rows],
  ([id], [before] = ["", []]) => {
    if (id !== before) heading.value = "";
    const row = rows.value.find((each) => each.id === id);
    if (row) heading.value = nameOfPlace(row);
  },
  { immediate: true },
);

// To the files somebody chose, and back to the list they chose from: the link
// that was pressed is gone.
watch(of, async (id) => {
  await nextTick();
  document.getElementById(id ? "storage-of" : `storage-tab-${by.value}`)?.focus();
});
</script>

<template>
  <div class="flex-1 overflow-y-auto">
    <header class="flex h-12 shrink-0 items-center gap-3 border-b px-4">
      <NuxtLink
        :to="localeRoute({ name: 'settings', query: { tab: 'more' } })"
        class="btn btn-ghost size-7 px-0"
        :aria-label="$ts('admin.backToSettings')"
      >
        <ArrowLeft class="size-4" />
      </NuxtLink>
      <h1 class="text-sm font-semibold">{{ $t("storage.title") }}</h1>
    </header>

    <div class="max-w-4xl px-4 py-6">
      <div
        v-if="lacking"
        class="flex gap-3 rounded-lg border border-destructive/30 bg-destructive/8 p-4"
        role="alert"
      >
        <ShieldAlert class="mt-0.5 size-4 shrink-0 text-destructive" />
        <div class="text-sm">
          <p class="font-medium text-destructive">{{ failure }}</p>
          <p class="mt-1 text-muted-foreground">
            {{ $t("admin.needsPermissionBefore") }}
            <code class="rounded bg-muted px-1 py-0.5 font-mono text-xs">{{ lacking }}</code>
            {{ $t("admin.needsPermissionAfter") }}
          </p>
        </div>
      </div>

      <template v-else>
        <div v-if="latest" class="space-y-1.5" data-space-used>
          <p class="text-sm font-medium">
            {{
              latest.limit
                ? $t("storage.usedOf", {
                    used: readableSize(latest.used),
                    limit: readableSize(latest.limit),
                  })
                : $t("storage.used", { used: readableSize(latest.used) })
            }}
          </p>
          <SpaceBar :used="latest.used" :limit="latest.limit" />
        </div>
        <div class="mt-2 space-y-1 text-xs text-muted-foreground">
          <p>{{ $t("storage.addUp") }}</p>
          <p>
            {{ $t("storage.notCounted") }}
            <NuxtLink
              v-if="can('server.backup') || can('server.restore')"
              :to="localeRoute({ name: 'backups' })"
              class="font-medium text-foreground underline"
              >{{ $t("operations.title") }}</NuxtLink
            >
          </p>
        </div>

        <div v-if="of" class="mt-6">
          <NuxtLink :to="to(by)" class="btn btn-ghost -ml-2 h-11">
            <ArrowLeft class="size-4" aria-hidden="true" />
            {{ $t(by === "person" ? "storage.allPeople" : "storage.allConversations") }}
          </NuxtLink>
          <h2
            id="storage-of"
            tabindex="-1"
            class="mt-1 text-sm font-semibold break-words outline-none"
          >
            <bdi>{{ heading || $t("files.title") }}</bdi>
          </h2>
          <StoredFiles
            :key="`${by} ${of}`"
            :by="by"
            :of="of"
            @named="(name) => (heading ||= name)"
            @removed="reload"
          />
        </div>

        <template v-else>
          <div
            role="tablist"
            :aria-label="$ts('storage.title')"
            class="mt-6 flex gap-1 border-b pb-px"
          >
            <button
              v-for="each in tabs"
              :id="`storage-tab-${each.name}`"
              :key="each.name"
              type="button"
              role="tab"
              :aria-selected="by === each.name"
              aria-controls="storage-panel"
              :tabindex="by === each.name ? 0 : -1"
              class="-mb-px min-h-11 border-b-2 px-3 text-sm font-medium transition-colors"
              :class="
                by === each.name
                  ? 'border-primary text-foreground'
                  : 'border-transparent text-muted-foreground hover:text-foreground'
              "
              @click="router.replace(to(each.name))"
              @keydown="moveBetweenTabs"
            >
              {{ each.label }}
            </button>
          </div>

          <div
            id="storage-panel"
            role="tabpanel"
            :aria-labelledby="`storage-tab-${by}`"
            :aria-busy="loading"
          >
            <ul class="mt-2">
              <li v-for="row in rows" :key="row.id">
                <NuxtLink
                  :to="to(by, row.id)"
                  class="flex min-h-12 items-center gap-3 rounded-lg px-2 py-1.5 transition-colors hover:bg-muted focus-visible:ring-2 focus-visible:ring-ring focus-visible:outline-none"
                >
                  <bdi class="min-w-0 flex-1 truncate text-sm font-medium">{{
                    nameOfPlace(row)
                  }}</bdi>
                  <span class="tabular shrink-0 text-right">
                    <span class="block text-sm">{{ readableSize(row.bytes) }}</span>
                    <span class="block text-xs text-muted-foreground">
                      {{
                        row.files === 1
                          ? $t("storage.filesOne")
                          : $t("storage.filesMany", { count: row.files })
                      }}
                    </span>
                  </span>
                  <ChevronRight class="size-4 shrink-0 text-muted-foreground" aria-hidden="true" />
                </NuxtLink>
              </li>
            </ul>
            <FileListEnd
              :loading="loading"
              :failure="failure"
              :started="rows.length > 0"
              :empty="latest && !rows.length ? $ts('storage.empty') : undefined"
              @more="more"
              @retry="reload"
            />
          </div>
        </template>
      </template>
    </div>
  </div>
</template>
