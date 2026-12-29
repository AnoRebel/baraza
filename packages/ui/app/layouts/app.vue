<script setup lang="ts">
import type { ConnectedServer, Room, UnreadCounts } from "@baraza/types";
import { useIntervalFn, useLocalStorage, useMediaQuery, useWindowFocus } from "@vueuse/core";

import { readFailure } from "#layers/ui/app/lib/reachability";
import { Button } from "#layers/ui/app/components/ui/button";

// Calls, on servers that offer them: rings arrive and calls go on wherever
// somebody is. Loaded after the page, never part of the first download.
const { offers: offersCapability } = useServerInfo();
const callsOffered = computed(() => offersCapability("calls"));
const transfersOffered = computed(() => offersCapability("direct-transfers"));
const eventsOffered = computed(() => offersCapability("events"));

/*
 * lastSeenRoomsKey holds the conversations somebody is in.
 *
 * Only what the sidebar draws. Membership is checked by the server on every
 * request, so a stale list here shows a conversation that will refuse to open
 * rather than granting access to one.
 */
const lastSeenRoomsKey = "baraza.lastseen.rooms";

/**
 * The application shell: sidebar beside content, on every signed-in page.
 *
 * Room and unread state is loaded here rather than in each page, so moving
 * between conversations does not refetch the navigation and the unread badges
 * stay correct wherever you are.
 */

const roomsApi = useRooms();
const api = useApi();
const router = useRouter();
const { $t, $ts, $localeRoute: localeRoute } = useI18n();
const { can } = useAuth();

/*
 * The introduction, the first time somebody arrives.
 *
 * Asked for here, with the other composables, and deliberately not further
 * down beside the watcher that offers it. Everything below awaits, and a
 * composable called after an await in a `<script setup>` that suspends has no
 * component instance to inject from — useTour reaches for the transport, so it
 * threw "no API client has been provided" from a layout whose first line had
 * injected one perfectly well. When it is *offered* is the watcher's business;
 * where it is *obtained* has to be before the first await.
 */
const tour = useTour();

const rooms = ref<Room[]>([]);
const direct = ref<Room[]>([]);
const unread = ref<UnreadCounts>({});
const servers = ref<ConnectedServer[]>([]);
/*
 * Whether the channel list is showing on a narrow screen.
 *
 * Provided rather than passed down, because what opens it is a button in a
 * page's own header — the layout owns the drawer, and threading a prop and an
 * event through every page to reach one button would be worse than a value
 * they can ask for.
 */
const navigationOpen = ref(false);
provide("navigationOpen", navigationOpen);

// Closed on every navigation: a drawer still covering the conversation
// somebody just chose is a drawer they have to dismiss twice.
const route = useRoute();
/** Whether this screen was chosen in the drawer, which has just been closed. */
let chosenInDrawer = false;
watch(
  () => route.fullPath,
  () => {
    chosenInDrawer = navigationOpen.value;
    navigationOpen.value = false;
  },
);

/*
 * Whether the new-channel panel is open, and whether the shortcut reference is.
 *
 * Shared state for the same reason the search palette is: on the desktop these
 * are menu items, and the menu is rendered above this layout where a local ref
 * cannot be reached.
 */
const creating = useState("channel.creating", () => false);

// Direct conversations are listed separately, so they are excluded here even
// though the room list returns them alongside channels.
const joined = computed(() => rooms.value.filter((room) => room.member && room.kind !== "direct"));
const available = computed(() =>
  rooms.value.filter((room) => !room.member && room.kind !== "direct"),
);

/*
 * What this person has chosen for themselves — pins, mutes, their status —
 * read when the application opens and again whenever its window comes back
 * into focus, which is when another device's changes are worth catching up
 * on. Not on every navigation: none of it changes by moving between
 * conversations. Each keeps its last answer when it cannot get a new one.
 */
const pinnedRooms = usePinnedRooms();
const notificationPreferences = useNotificationPreferences();
const scheduledMessages = useScheduled();
const ownStatus = useOwnStatus();

function refreshPersonal() {
  void pinnedRooms.refresh();
  void notificationPreferences.refresh();
  void ownStatus.refresh();
  void scheduledMessages.refresh();
  // A detected location, kept current at most every few hours and never by
  // asking: loaded separately, so it costs the first page nothing.
  void import("#layers/ui/app/lib/locationrefresh")
    .then(({ refreshLocation }) => refreshLocation(api))
    .catch(() => {});
}
refreshPersonal();
const focused = useWindowFocus();
watch(focused, (isFocused) => isFocused && refreshPersonal());

/*
 * Scheduled messages leave the list as they are sent, which happens on the
 * server's timer rather than in answer to anything here. Looked at again each
 * minute while there is anything to look at, and not at all otherwise.
 */
useIntervalFn(() => {
  if (scheduledMessages.scheduled.value.length) void scheduledMessages.refresh();
}, 60_000);

/*
 * The status lapses, and an automatic reply's window closes, on the server's
 * clock too — so while either could change by itself, the foot of the
 * sidebar asks again each minute rather than going on saying "automatic reply
 * on" for one that ended hours ago.
 */
useIntervalFn(() => {
  const own = ownStatus.own.value;
  if (own.automaticReply || own.expiresAt) void ownStatus.refresh();
}, 60_000);

async function refresh() {
  try {
    const [all, conversations, counts] = await Promise.all([
      roomsApi.list(),
      roomsApi.listDirect(),
      roomsApi.unread(),
    ]);
    rooms.value = all;
    direct.value = conversations;
    unread.value = counts;

    // Kept so that opening the application with no connection shows the
    // conversations somebody is in rather than an empty sidebar, which reads
    // as having been signed out of everything.
    try {
      localStorage.setItem(lastSeenRoomsKey, JSON.stringify({ rooms: all, direct: conversations }));
    } catch {
      // Full or refused. The sidebar simply starts empty next time.
    }
  } catch (cause) {
    /*
     * A server that could not be reached leaves the last known list in place.
     * A refusal does not: the server has answered, and showing conversations
     * somebody may no longer be in would be worse than showing none.
     */
    if (readFailure(cause) === "unreachable") restoreRooms();

    // Navigation is not worth interrupting someone over; the page they are on
    // reports its own failures.
  }
}

/** The conversations this browser last saw, if the server cannot be reached. */
function restoreRooms() {
  try {
    const stored = localStorage.getItem(lastSeenRoomsKey);
    if (!stored) return;

    const parsed = JSON.parse(stored) as { rooms?: Room[]; direct?: Room[] };
    if (parsed.rooms) rooms.value = parsed.rooms;
    if (parsed.direct) direct.value = parsed.direct;
  } catch {
    // Unreadable, so the sidebar stays as it is.
  }
}

/*
 * Whether the search palette is open.
 *
 * Shared state rather than a local ref, because something outside this layout
 * has to be able to open it: on the desktop the menu bar owns Ctrl+K — GTK
 * claims the accelerator before the webview sees the keystroke — so the menu
 * emits an event that the application root turns into this. A ref here would
 * be unreachable from there, which is why the menu item did nothing.
 */
const searching = useState("search.open", () => false);
const showingShortcuts = useState("shortcuts.open", () => false);

/*
 * Whether the interface preferences are open, from the palette or the
 * shortcut list. Shared state for the same reason the search palette is.
 */
const showingInterface = useState("interface.open", () => false);
// How it looks, from the sidebar's appearance menu or the palette.
const showingAppearance = useState("appearance.open", () => false);

/*
 * Whether each has ever been opened, so it is fetched on first use and then
 * kept — staying mounted is what lets it animate out as well as in.
 */
const opened = reactive({
  // The palette too: nobody needs it to see the application, only once they
  // reach for it, and it is one of the larger things the layout carried.
  search: false,
  shortcuts: false,
  interface: false,
  appearance: false,
  newMessage: false,
  status: false,
  scheduled: false,
  newChannel: false,
});
// Gone when it is closed, and the camera with it.
const scanning = useState("scan.open", () => false);
// By a page with another layout too, which would leave it to open here again.
onBeforeUnmount(() => (scanning.value = false));
const newMessage = useNewMessage();
const showingStatus = useState("status.open", () => false);
const showingScheduled = useScheduled().showing;
watchEffect(() => {
  if (searching.value) opened.search = true;
  if (showingShortcuts.value) opened.shortcuts = true;
  if (showingInterface.value) opened.interface = true;
  if (showingAppearance.value) opened.appearance = true;
  if (newMessage.state.value.open) opened.newMessage = true;
  if (showingStatus.value) opened.status = true;
  if (showingScheduled.value.open) opened.scheduled = true;
  if (creating.value) opened.newChannel = true;
});
const { notice } = useNotice();

/** Puts all of them away, one of which could not be shown, to be opened anew. */
function closeOpened() {
  for (const open of [
    searching,
    showingShortcuts,
    showingInterface,
    showingAppearance,
    showingStatus,
    scanning,
    creating,
  ])
    open.value = false;
  newMessage.state.value = { open: false };
  showingScheduled.value = { open: false };
  for (const name of Object.keys(opened) as (keyof typeof opened)[]) opened[name] = false;
}

/*
 * Where the address says somebody is, for what is drawn anew on another page.
 * The router's own: Nuxt's waits for the page to have been drawn, which one
 * that failed never is.
 */
const address = computed(() => router.currentRoute.value.fullPath);
const nuxt = useNuxtApp();
/** Has the sidebar mark, and the drawer close for, a page that failed on the way in. */
const arrive = () => (nuxt._route as { sync?: () => void }).sync?.();

// The pictures people chose, read once for every face this layout draws, and
// again on coming back to the window after a while, so a picture somebody else
// changed in the meantime shows without a reload.
const avatars = useAvatars();
onMounted(() => void avatars.load());
watch(focused, (now) => {
  if (now) void avatars.refreshIfStale();
});

/*
 * Whether the sidebar is put away on a wide screen.
 *
 * Kept in this browser: somebody who wants the conversation full width wants
 * it next time too. On a narrow screen the sidebar is a drawer already, and
 * the same key opens and closes that instead.
 */
const sidebarHidden = useLocalStorage("baraza-sidebar-hidden", false, { writeDefaults: false });
const wide = useMediaQuery("(min-width: 768px)");

/** Where the sidebar goes, and what stands there if it cannot be shown. */
const sidebarPlace = computed(() => [
  "max-md:fixed max-md:inset-y-0 max-md:left-0 max-md:z-40 max-md:transition-transform max-md:duration-(--motion-duration-slow) max-md:ease-(--motion-ease-out)",
  navigationOpen.value ? "max-md:translate-x-0" : "max-md:-translate-x-full",
  sidebarHidden.value && "md:hidden",
]);

function toggleSidebar() {
  if (wide.value) sidebarHidden.value = !sidebarHidden.value;
  else navigationOpen.value = !navigationOpen.value;
}

/**
 * Goes somewhere by route name, if that somewhere exists here.
 *
 * The desktop client shares this layout and has no projects or directory
 * screens yet; there the key is left alone rather than navigating to nothing.
 */
function go(name: string, params?: Record<string, string>) {
  if (!router.hasRoute(name)) return false;
  void router.push(localeRoute({ name, params }));
}

/*
 * The keyboard, bound once for the whole application.
 *
 * Here rather than in each page because a shortcut that worked on one screen
 * and not another would be one nobody relies on. What a particular screen
 * means by a key — focusing its message box, opening a thread, filing an
 * issue — is registered by that screen with useShortcutAction, because only
 * it knows what "the last message" or "this project" is.
 */
useShortcuts({
  search: () => (searching.value = !searching.value),
  reference: () => (showingShortcuts.value = !showingShortcuts.value),

  // Switching channel is search with the channels already in front of you;
  // there is no second palette to write.
  switchConversation: () => (searching.value = true),

  previousConversation: () => moveChannel(-1),
  nextConversation: () => moveChannel(1),
  previousUnread: () => moveToUnread(-1),
  nextUnread: () => moveToUnread(1),

  sidebar: toggleSidebar,

  goConversations: () => go("index"),
  goProjects: () => go("projects"),
  goIssues: () => go("issues"),
  goSettings: () => go("settings"),
  goDirectory: () => go("directory"),
  goBoard: () => {
    // The board of the project somebody is in: from its own pages by its key,
    // and from an issue by the key its reference starts with.
    const key =
      typeof route.params.key === "string"
        ? route.params.key
        : typeof route.params.ref === "string"
          ? route.params.ref.split("-")[0]
          : undefined;
    if (!key) return false;
    return go("projects-key-board", { key });
  },

  /*
   * Escape, once everything nearer the focus has had it.
   *
   * A modal dialog closes itself. Otherwise somebody in a text field leaves
   * it, and somebody who is not is closing whatever this layout has open.
   */
  escape: (event) => {
    if (document.querySelector('[aria-modal="true"]')) return false;

    const target = event.target as HTMLElement | null;
    if (target && (target.matches("input, textarea, select") || target.isContentEditable)) {
      target.blur();
      return;
    }
    if (creating.value) return void (creating.value = false);
    if (navigationOpen.value) return void (navigationOpen.value = false);
    return false;
  },
});

await refresh();

/**
 * Offers an introduction to somebody who has not had it.
 *
 * On arriving at each screen rather than on mount, because settings shares
 * this layout: asking to be shown around from there navigates here without
 * mounting anything. When somebody is in the middle of something it is left
 * for the next screen, not sprung on them the moment they finish.
 */
async function introduce(path: string) {
  // Down with the screen it describes. Withdrawn rather than dismissed:
  // somebody who navigated away has not said they have read it.
  tour.withdraw();

  const name = await tour.next(path);
  if (!name) return;
  const { appears, busy, chatTour, codesTour, filesTour } =
    await import("#layers/ui/app/lib/introductions");

  // All but the one to files are in the sidebar, which on a phone is a drawer.
  const inSidebar = name !== "files";
  const wanted = () =>
    route.path === path && !busy() && (wide.value || navigationOpen.value === inSidebar);
  if (busy() || route.path !== path) return;
  if (inSidebar && !wide.value) {
    // Not over the conversation somebody has just chosen in it.
    if (chosenInDrawer) return;
    navigationOpen.value = true;
  }

  const [steps, target] = {
    chat: [chatTour, "[data-tour='channels']"] as const,
    files: [filesTour, "[data-tour~='options']"] as const,
    codes: [codesTour, "[data-tour='settings']"] as const,
  }[name];
  if (!(await appears(target, wanted))) return;
  // Below many channels it may have to be brought into sight.
  if (name === "codes") document.querySelector("[data-scan]")?.scrollIntoView({ block: "nearest" });
  await tour.give(name, steps($ts), wanted);
}
watch(() => route.path, introduce, { immediate: true });

// The first has nothing to point at while the sidebar is put away, so it
// waits for somebody to bring it back.
watch(sidebarHidden, async (hidden) => {
  if (!hidden && (await tour.offered("chat"))) await introduce(route.path);
});

/**
 * Loads the servers this one is connected to.
 *
 * Federation is off by default and is a later capability, so a server that
 * does not offer it answers with a refusal or nothing at all. Either way the
 * section stays empty rather than the navigation failing to load.
 */
async function loadServers() {
  try {
    servers.value = await api.get<ConnectedServer[]>("/api/federation/servers");
  } catch {
    servers.value = [];
  }
}

await loadServers();

// Unread counts change as messages arrive elsewhere, so they are refreshed on
// navigation rather than only at load.
watch(() => router.currentRoute.value.fullPath, refresh);

/*
 * Moving between channels in the order the sidebar shows them.
 *
 * The joined ones only: stepping into a channel somebody has not joined would
 * be joining it by accident, which is not what an arrow key should do.
 */
function moveChannel(direction: number) {
  const rooms = joined.value;
  if (!rooms.length) return;

  const current = rooms.findIndex((room) => route.params.id === room.id);
  // From anywhere else, the first channel — a person pressing this from
  // settings means "take me to a conversation".
  const next = current < 0 ? 0 : (current + direction + rooms.length) % rooms.length;

  void router.push(localeRoute({ name: "rooms-id", params: { id: rooms[next]!.id } }));
}

/*
 * Moving to the next conversation with something unread, in sidebar order.
 *
 * Channels then direct messages, which is the order they are listed. Wraps,
 * so pressing it repeatedly visits every unread conversation and comes back.
 */
function moveToUnread(direction: number) {
  const order = [...joined.value, ...direct.value];
  if (!order.length) return;

  const current = order.findIndex((room) => route.params.id === room.id);
  for (let step = 1; step <= order.length; step++) {
    const index =
      ((((current < 0 ? -1 : current) + direction * step) % order.length) + order.length) %
      order.length;
    const room = order[index]!;
    // Not into a muted conversation: somebody who silenced it asked not to
    // be taken there by what arrives in it.
    if (unread.value[room.id] && !notificationPreferences.of(room.id).muted) {
      void router.push(localeRoute({ name: "rooms-id", params: { id: room.id } }));
      return;
    }
  }
}

/*
 * Moving between channels, shared with whatever asks.
 *
 * The keyboard and a swipe do the same thing, so they call the same function:
 * two implementations of "next channel" would eventually disagree about what
 * next means.
 */
provide("moveChannel", moveChannel);

// Available to pages that change room state, so the sidebar stays current.
provide("refreshRooms", refresh);
// Lets the sidebar's search box open the palette rather than owning a second,
// weaker search of its own.
provide("openSearch", () => {
  searching.value = true;
});
</script>

<template>
  <div data-shell class="flex h-dvh overflow-hidden bg-background">
    <!--
      The sidebar is a column beside the conversation on a wide screen and a
      drawer over it on a narrow one.

      One component in both cases rather than two that drift: what changes is
      where it sits, which is a matter of layout, not of what a sidebar is. On
      a phone it slides in over the conversation because 240 pixels of a
      390-pixel screen is most of the screen — beside the messages there would
      be room for about four words a line.
    -->
    <CrashGuard
      class="w-60 border-r bg-surface-sunken md:flex-none"
      :class="sidebarPlace"
      @retry="refresh"
    >
      <AppSidebar
        :rooms="joined"
        :direct="direct"
        :available="available"
        :unread="unread"
        :can-create="can('channel.create')"
        :servers="servers"
        :class="sidebarPlace"
        @create="creating = true"
        @search="searching = true"
      />
    </CrashGuard>

    <!--
      The backdrop that dismisses the drawer.

      Only on a narrow screen, and only while it is open: on a wide one the
      sidebar is part of the layout and there is nothing to dismiss.
    -->
    <Transition name="motion-fade">
      <button
        v-if="navigationOpen"
        type="button"
        class="fixed inset-0 z-30 bg-background/60 backdrop-blur-sm md:hidden"
        :aria-label="$ts('nav.closeChannelList')"
        @click="navigationOpen = false"
      />
    </Transition>

    <!--
      The way back to a sidebar that was put away, for somebody who did it by
      key and does not remember which. Only on a wide screen, where hiding it
      is possible at all.
    -->
    <Button
      v-if="sidebarHidden"
      variant="outline"
      size="icon"
      class="fixed bottom-3 left-3 z-20 max-md:hidden"
      :label="$ts('interface.showSidebar')"
      @click="sidebarHidden = false"
    >
      <Icon name="lucide:panel-left-open" class="size-4" aria-hidden="true" />
    </Button>

    <main class="flex min-w-0 flex-1 flex-col">
      <CrashGuard :reset="address" @failed="arrive">
        <slot />
        <!-- What opens the sidebar on a phone is in the page that is not there. -->
        <template #more>
          <Button
            variant="outline"
            class="md:hidden pointer-coarse:h-11"
            @click="navigationOpen = true"
          >
            <Icon name="lucide:menu" class="size-4" aria-hidden="true" />
            {{ $t("nav.channels") }}
          </Button>
        </template>
      </CrashGuard>
    </main>

    <!-- A call goes on whatever page somebody moves to. -->
    <CrashGuard away :reset="address"><LazyCallHost v-if="callsOffered" /></CrashGuard>
    <CrashGuard away :reset="address"><LazyTransferHost v-if="transfersOffered" /></CrashGuard>
    <!-- Reminders of events, at the corner of whatever page this is. -->
    <CrashGuard away :reset="address">
      <LazyEventsReminderToast v-if="eventsOffered" />
    </CrashGuard>

    <CrashGuard away @failed="closeOpened">
      <LazySearchPalette
        v-if="opened.search"
        v-model="searching"
        @shortcuts="showingShortcuts = true"
        @create-channel="creating = true"
      />

      <!-- Loaded when first opened: neither is part of what somebody needs to
         see the application, so neither belongs in its first download. -->
      <LazyShortcutReference
        v-if="opened.shortcuts"
        v-model="showingShortcuts"
        @preferences="showingInterface = true"
      />
      <LazyInterfacePreferencesDialog v-if="opened.interface" v-model="showingInterface" />
      <LazyAppearanceDialog v-if="opened.appearance" v-model="showingAppearance" />
      <LazyNewMessageDialog v-if="opened.newMessage" />
      <LazyScanDialog v-if="scanning" @close="scanning = false" />
      <LazyStatusDialog v-if="opened.status" v-model="showingStatus" />
      <LazyScheduledList v-if="opened.scheduled" :rooms="[...joined, ...direct]" />
      <LazyNewChannelPanel v-if="opened.newChannel" v-model="creating" />
    </CrashGuard>

    <!-- What a menu that has already closed did, or could not do. The live
         region is always there, so what appears in it is announced. -->
    <div role="status" class="fixed bottom-6 left-1/2 z-[60] -translate-x-1/2">
      <Transition name="motion-toast">
        <p
          v-if="notice"
          :key="notice.at"
          class="w-max max-w-[calc(100vw-2rem)] rounded-[1.25rem] bg-foreground px-4 py-2 text-center text-xs font-medium text-background shadow-lg"
        >
          {{ notice.text }}
        </p>
      </Transition>
    </div>
  </div>
</template>
