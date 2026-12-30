<script setup lang="ts">
import { useDropZone, useIntervalFn, useMediaQuery } from "@vueuse/core";
import type {
  Attachment,
  Call,
  LiveEventPayload,
  Message,
  MessageAction,
  MessageLifetime,
  Presence,
  PrivateReply,
  Room,
  ThreadSummary,
  TypingPerson,
} from "@baraza/types";
import { isApiError } from "@baraza/types";
import { readFailure } from "#layers/ui/app/lib/reachability";
import type { Queued } from "#layers/ui/app/lib/outbox";
import { whyNotSent } from "#layers/ui/app/lib/not-sent";
import type { MenuItem } from "#layers/ui/app/components/ContextMenu.vue";
import type { HeaderActions } from "#layers/ui/app/lib/conversationmenu";
import {
  ArrowDown,
  Check,
  CheckSquare,
  ChevronDown,
  CircleAlert,
  Clock,
  CloudOff,
  Copy,
  Eye,
  EyeOff,
  Folder,
  Timer,
  Flag,
  Forward,
  Globe,
  Hash,
  Languages,
  Lock,
  Menu,
  MessageSquareText,
  Paperclip,
  Phone,
  Pencil,
  Pin,
  ShieldOff,
  Trash2,
  X,
  UserX,
  Video,
  BellOff,
  CalendarClock,
  MoreHorizontal,
} from "lucide-vue-next";
import { otherParticipants } from "#layers/ui/app/lib/sidebar";
import { Avatar } from "#layers/ui/app/components/ui/avatar";
import { Bubble } from "#layers/ui/app/components/ui/bubble";
import { Message as MessageRow, MessageGroup } from "#layers/ui/app/components/ui/message";
import { Separator } from "#layers/ui/app/components/ui/separator";
import { Skeleton } from "#layers/ui/app/components/ui/skeleton";
import { Spinner } from "#layers/ui/app/components/ui/spinner";
import { Button } from "#layers/ui/app/components/ui/button";
import { atTime, onDay } from "#layers/ui/app/lib/dates";
import { isTyping } from "#layers/ui/app/lib/shortcuts";
import { plainText } from "#layers/ui/app/lib/formatting";
import { foldMessages, groupWithLines } from "#layers/ui/app/lib/timeline";
import { isOwnAddress, nameAt, nameOf } from "#layers/ui/app/lib/names";
import IssueFromMessage from "#layers/ui/app/components/projects/IssueFromMessage.vue";
import TranslationRoomToggle from "#layers/ui/app/components/translation/TranslationRoomToggle.vue";

const { $t, $ts } = useI18n();

/*
 * The conversation this shows, given by whichever page renders it.
 *
 * A prop rather than the route, because this is the shared body of a
 * conversation and each client wraps it in its own thin page — the web reads
 * the room from its route, the desktop from its own. Taking the route here
 * would tie the shared component to one client's routing.
 */
const props = defineProps<{ roomId: string }>();
const roomId = computed(() => props.roomId);

/*
 * The route, for the query alone — which message to open at, and the counter
 * that makes the same jump distinct. The room itself is the prop above, given
 * by whichever page wraps this; the query is read here because both clients
 * carry it the same way and a search result names its message in it.
 */
const route = useRoute();

const { user, can } = useAuth();
const roomsApi = useRooms();

/*
 * What the reader has chosen about this conversation for themselves: muted or
 * not, pinned or not, what is waiting to be sent here. The same menu as the
 * sidebar's, so the two never offer different things.
 */
const conversationMenu = useConversationMenu();
const notificationPreferences = useNotificationPreferences();
const scheduledMessages = useScheduled();
const waitingHere = computed(() => scheduledMessages.inRoom(roomId.value));

/*
 * Whether a file may be sent straight to the other person's device: a direct
 * conversation with one other person, on this server, which offers it.
 */
const directTransferOffered = computed(
  () =>
    room.value?.kind === "direct" &&
    !room.value.homeServer &&
    otherParticipants(room.value, user.value ? nameOf(user.value) : undefined).length === 1 &&
    serverOffers("direct-transfers"),
);

/**
 * What the reader calls the conversation: a direct one by who it is with. An
 * older server names the reader as well, so otherParticipants takes that out.
 */
const title = computed(() => {
  if (!room.value) return $ts("room.loading");
  return room.value.kind === "direct"
    ? otherParticipants(room.value, user.value ? nameOf(user.value) : undefined).join(", ")
    : room.value.name;
});

async function openConversationMenu(event: MouseEvent) {
  const opener = event.currentTarget as Element;
  if (!room.value) return;
  contextMenu.showFrom(
    opener,
    await conversationMenu.itemsFor(room.value, {
      ...(narrow.value ? headerActions() : {}),
      code: {
        room: room.value,
        address: serverInfo.value?.canonicalAddress,
        invitations: serverOffers("invitations"),
        show: () => (showingCode.value = true),
      },
    }),
  );
}
/** The channel's own code, or an invitation to it. */
const showingCode = ref(false);

/** What a wide header has a button for, for the menu on a phone. */
function headerActions(): HeaderActions {
  const { offered, available, on, toggle } = roomTranslation;
  return {
    files: room.value?.member ? toggleFiles : undefined,
    translation: offered.value
      ? {
          label: available.value
            ? $ts("translation.translateConversation")
            : $ts("translation.setUp"),
          on: available.value ? on.value : undefined,
          toggle,
        }
      : undefined,
    settings: channelSettings.value?.offered ? channelSettings.value.show : undefined,
    bans: can("moderation.restrict")
      ? { shown: showBans.value, toggle: () => (showBans.value = !showBans.value) }
      : undefined,
  };
}
const roomTranslation = useRoomTranslation(roomId);
const channelSettings = ref<{ offered: boolean; show: () => void } | null>(null);
const refreshRooms = inject<() => Promise<void>>("refreshRooms", async () => {});

const room = ref<Room | null>(null);
const timeline = useTimeline(roomId);
const { events: messages, hasOlder, hasNewer, loadingMore } = timeline;
const error = ref<string | null>(null);
const loading = ref(true);
const editing = ref<string | null>(null);
const editDraft = ref("");

const timelineElement = ref<HTMLElement | null>(null);
/** How this reader has their own chats look, for what scrolls the messages. */
const { drawn: chatLook } = useChatLook();
const timelineContent = ref<HTMLElement | null>(null);
const section = ref<HTMLElement | null>(null);
/** Where the reader is in it, and going elsewhere: scrolling reads further pages. */
const place = useTimelinePlace(timelineElement, timelineContent, timeline, loading, () =>
  refreshReactions(),
);
const { atLatest, measure, show, scrollToLatest } = place;
/** The message box, shared with the thread: see MessageComposer. */
const composer = ref<{
  focus: () => void;
  addFiles: (files: File[]) => void;
  isEmpty: () => boolean;
  takeBack: (text: string, files: Attachment[], token?: string) => void;
} | null>(null);
const threadPanel = ref<{
  receive: (event: Message) => void;
  reload: () => Promise<void>;
  focus: () => void;
} | null>(null);
const outbox = useOutbox();
const sending = useOutboxSending();
const keepsUnsent = Boolean(useUnsentReplies());
// Translation offered inline, with whichever provider this person chose.
const translation = useTranslation();

/** What this conversation is still holding, oldest first. */
const held = computed(() => outbox.waitingIn(roomId.value));
const notSent = computed(() =>
  held.value.filter(({ state }) => state === "refused" || state === "unsure"),
);
const waiting = computed(() => held.value.filter((message) => !notSent.value.includes(message)));

const lastSeen = useLastSeen();
const marks = useSensitiveMarks();
const { markOf } = marks;

/*
 * When what is on screen was last confirmed, or null if it is current.
 *
 * Drives the notice above the timeline. Somebody has to be able to tell a
 * conversation they are watching from one they are remembering.
 */
const showingLastSeen = ref<number | null>(null);

/** Those that are to come back once it is known that they did not go. */
const takingBack = ref(new Set<string>());

/*
 * Takes a message that has not gone back to the message box, to be changed: its
 * words and files, after anything being written there. Making somebody write it
 * again would be a strange reward for noticing a mistake in time.
 *
 * Words alone, in an empty box, go again under the token they had: if they
 * arrive after all, sending them unchanged is answered with that message. That
 * cannot be said of anything else, so one being sent now is waited for, and left
 * alone if it went.
 */
async function takeBack(message: Queued) {
  const { clientToken, body, attachmentIds } = message;
  const wordsOnly = attachmentIds.length === 0;
  if (!(wordsOnly && composer.value?.isEmpty())) {
    takingBack.value.add(clientToken);
    const here = await outbox.settled(clientToken);
    takingBack.value.delete(clientToken);
    if (!here || message.roomId !== roomId.value) return;
  }
  if (!composer.value) return;
  outbox.unsend(clientToken);
  // The files are gone where that is why it was refused.
  const files = message.status === 404 ? [] : attachmentIds;
  composer.value.takeBack(
    body,
    files.map(
      (id) =>
        message.files?.find((file) => file.id === id) ??
        // From a version that kept no names.
        ({ id, filename: $ts("storage.filesOne"), size: 0 } as Attachment),
    ),
    wordsOnly ? clientToken : undefined,
  );
}

/** Whether there is a message box here to take a message back to. */
const canWrite = computed(() => Boolean(room.value?.member && !room.value.archived));

const filesOf = ({ files }: Queued) =>
  files?.map(({ filename }) => filename).join(", ") || $ts("storage.filesOne");
/** A message in short: its words, or the names of its files. */
const inShort = (message: Queued) => plainText(message.body) || filesOf(message);

const labelOf = ({ state }: Queued) =>
  state === "unsure" ? $ts("room.maybeNotSent") : $ts("room.notSent");

function tryAgain(clientToken: string) {
  outbox.again(clientToken, room.value ? Boolean(room.value.homeServer) : undefined);
  // Said again if it is refused again, in the same words.
  arrivedAt.value = "";
  // The button goes with what it was about.
  timelineElement.value?.focus({ preventScroll: true });
  void sending.send();
}

function deleteNotSent(clientToken: string) {
  outbox.unsend(clientToken);
  timelineElement.value?.focus({ preventScroll: true });
}

// Actions are reachable three ways: hover controls with a pointer, a context
// menu by right-click or long press, and the keyboard. A touch screen has no
// hover, so without the menu those actions would be unreachable on a phone.
const contextMenu = useContextMenu();

/** The message awaiting confirmation, if any. Deleting cannot be undone. */
const pendingDelete = ref<{ id: string; body: string } | null>(null);
/** Whether anybody's messages may be deleted here, and so a thread's replies. */
const mayDeleteAny = computed(() => room.value?.mayDeleteAny ?? false);

const openThreadId = ref<string | null>(null);
/** A reply to bring into view when the thread opens, for a jump to one. */
const threadHighlight = ref<string | null>(null);
/** Whether the media and files are open beside the conversation, where a thread would be. */
const filesOpen = ref(false);
const filesPanel = ref<{ receive: (event: Message) => void; reload: () => Promise<void> } | null>(
  null,
);
const filesButton = ref<{ $el?: HTMLElement } | null>(null);
const menuButton = ref<{ $el?: HTMLElement } | null>(null);
/** Under the header on a phone, for what the header says about the conversation. */
const statusLine = ref<HTMLElement | null>(null);
/** Where a panel fills the screen, over the conversation. */
const narrow = useMediaQuery("(max-width: 767.98px)");

function toggleFiles() {
  if (filesOpen.value) return closeFiles();
  openThreadId.value = null;
  filesOpen.value = true;
}

function closeFiles() {
  filesOpen.value = false;
  returnFocus(filesButton.value);
}

/** The keyboard goes back to the button that opened something, or on a phone to the menu it was in. */
function returnFocus(button: { $el?: HTMLElement } | null = null) {
  void nextTick(() => (narrow.value ? menuButton.value : button)?.$el?.focus());
}

/** Puts away whatever was opened over the conversation, one of which could not be shown. */
function closeDialogs() {
  contextMenu.close();
  issueLinks.filing.value = null;
  pendingDelete.value = null;
  fileDeletion.asking.value = null;
  blocking.value = null;
  banning.value = null;
  forwarding.value = [];
  reporting.value = null;
  expiring.value = null;
  showingCode.value = false;
}

function goToFile(eventId: string) {
  if (narrow.value) closeFiles();
  void jumpTo(eventId);
}

const threadSummaries = ref<Record<string, ThreadSummary>>({});

const reactions = useReactions(roomId);
const pins = usePins(roomId);
// Which messages here became issues, and turning another into one.
const issueLinks = useIssueLinks(roomId);

/*
 * Messages the reader has picked out, for acting on several at once.
 *
 * A Set rather than a flag on each message: the timeline is rebuilt from the
 * event log on every change, so a flag stored on a message would be lost the
 * moment an edit or a deletion arrived.
 */
const selected = ref<Set<string>>(new Set());
const selecting = computed(() => selected.value.size > 0);

/** What is being forwarded, or reported, while the dialog is open. */
const forwarding = ref<string[]>([]);
const reporting = ref<{ id: string; body: string } | null>(null);
const expiring = ref<{ id: string; current?: MessageLifetime } | null>(null);

function toggleSelected(messageId: string) {
  const next = new Set(selected.value);
  if (next.has(messageId)) {
    next.delete(messageId);
  } else {
    next.add(messageId);
  }
  selected.value = next;
}

function clearSelection() {
  selected.value = new Set();
}

/*
 * Brief confirmations for the two actions that leave no trace.
 *
 * A scheduled message does not appear in the conversation and a report has no
 * visible effect, so without a word somebody would do either of them twice.
 *
 * Declared here, above everything that sets them: const is not hoisted, and
 * assigning to one of these from a handler defined earlier in the file threw a
 * reference error that silently swallowed the confirmation.
 */
const reported = ref(false);

watch(reported, (done) => {
  if (done) setTimeout(() => (reported.value = false), 4000);
});

/*
 * The tab reads as the conversation, with unread messages counted in front.
 *
 * A count in the title is what makes a background tab useful: somebody working
 * in another window sees "(3) General" without switching to it, which is the
 * whole reason a browser puts the title where it does.
 *
 * The conversation's own unread count rather than every notification: this tab
 * is that conversation, and a number covering other channels would be a number
 * about something the reader is not looking at.
 */
useHead({
  title: computed(() => {
    const waiting = room.value ? unreadHere.value : 0;
    return waiting > 0 ? `(${waiting}) ${title.value}` : title.value;
  }),
});

/** How many messages are unread in this conversation. */
const unreadHere = ref(0);

const api = useApi();

/*
 * The layout's drawer, on a narrow screen.
 *
 * Injected rather than passed: the drawer belongs to the layout, and the
 * button that opens it is in this page's own header. A fallback ref keeps this
 * page usable outside that layout — a test rendering it alone should not need
 * to provide one.
 */
const navigationOpen = inject<Ref<boolean>>("navigationOpen", ref(false));

/*
 * Touch gestures over the conversation.
 *
 * Each is a shortcut for somebody who knows it and never the only way to reach
 * something: the channel list, the reply button and the refresh on reconnect
 * all still work. An interaction nobody can discover should not be the only
 * route to anything.
 */
const moveChannel = inject<(direction: number) => void>("moveChannel", () => {});

useConversationSwipes(timelineElement, {
  // Swiping a message opens a reply to it, which is what the reply action in
  // its own menu does.
  reply: (messageId) => openThread(messageId),
  previous: () => moveChannel(-1),
  next: () => moveChannel(1),
});

const pull = usePullToRefresh(timelineElement, () => refresh());

/*
 * What the keyboard can do to a conversation.
 *
 * Registered with the layout, which owns the bindings: only this page knows
 * where the message box is or which message is last, and only the layout knows
 * that a key was pressed. Each registration lasts while this is mounted, so on
 * any other screen the keys do nothing rather than reach into a conversation
 * that is no longer there.
 */

/** The newest message still standing, optionally only the reader's own. */
function lastMessage(onlyMine = false) {
  return [...visible.value]
    .reverse()
    .find((message) => !message.removed && (!onlyMine || isOwnAddress(user.value, message.sender)));
}

/** Opens the reader's own latest message for editing, if there is one. */
function editLast(): boolean {
  const mine = lastMessage(true);
  if (!mine || !room.value?.member) return false;
  startEditing(mine);
  void showInChannel(mine.id).catch(() => {});

  // Into the field, so the keyboard that asked for the edit can make it: an
  // edit box opened from a key and left unfocused is one more Tab hunt.
  void nextTick(() =>
    document
      .getElementById(`message-${mine.id}`)
      ?.querySelector<HTMLInputElement | HTMLTextAreaElement>("input, textarea")
      ?.focus(),
  );
  return true;
}

useShortcutAction("composer", () => {
  if (!composer.value) return false;
  composer.value.focus();
});

// The most recent message with something to reply to. Opening a thread on
// nothing would be a key that appears broken.
useShortcutAction("thread", () => {
  const last = lastMessage();
  if (!last) return false;
  openThread(last.id);
});

useShortcutAction("editLast", () => editLast());

/*
 * Reacting to the latest message: its own quick row is opened, and the first
 * reaction in it focused, so the arrow keys and Enter finish the job — the
 * same row a pointer would use, rather than a second way of reacting.
 */
useShortcutAction("react", () => {
  const last = lastMessage();
  if (!last || !room.value?.member) return false;

  const row = document.getElementById(`message-${last.id}`);
  const add = row?.querySelector<HTMLButtonElement>(".reaction-add");
  if (!add) return false;

  add.click();
  void nextTick(() => row?.querySelector<HTMLButtonElement>(".quick-emoji")?.focus());
});

useShortcutAction("markRead", () => {
  markCaughtUp();
  void backToLatest();
  void refreshRooms();
});

/*
 * Escape closes the thread beside the conversation — once somebody is out of
 * whatever field they were typing in. Leaving the field is the first Escape;
 * a thread closing under somebody mid-reply would lose their place.
 */
useShortcutAction("escape", (event) => {
  // Whatever is open over the thread is what this Escape closes: a menu, or a
  // picture from it.
  if (!openThreadId.value || isTyping(event)) return false;
  if (document.querySelector('[role="dialog"], [role="menu"]')) return false;
  openThreadId.value = null;
});

const personal = usePersonalModeration();

/** Who is about to be blocked, while the confirmation is up. */
const blocking = ref<{ sender: string } | null>(null);

/*
 * Blocks somebody by their address.
 *
 * Their identifier is found through search rather than carried on the message,
 * which names people by address so a federated sender reads the same as a
 * local one.
 */
async function blockSender(sender: string) {
  const username = shortName(sender);
  blocking.value = null;

  try {
    const found = await api.get<{ people: { id: string; username: string }[] }>(
      `/api/search/everything?q=${encodeURIComponent(username)}&messages=false`,
    );

    const person = found.people.find(
      (candidate: { id: string; username: string }) => candidate.username === username,
    );
    if (!person) {
      error.value = $ts("room.couldNotFindToBlock");
      return;
    }

    await personal.block(person.id);
  } catch {
    error.value = $ts("room.couldNotBlock");
    return;
  }
  blocked.value = true;

  // Read again, without what they said. A thread they began goes altogether.
  const root = visible.value.find(({ id }) => id === openThreadId.value);
  if (root?.sender === sender) openThreadId.value = null;
  await Promise.all([refresh(true), threadPanel.value?.reload()]);
}

/*
 * Said once, briefly.
 *
 * What they said here goes, but in a direct conversation it stays, and the
 * person blocked is not told. A word is what says so.
 */
const blocked = ref(false);
watch(blocked, (done) => {
  if (done) setTimeout(() => (blocked.value = false), 4000);
});

const showPinned = ref(false);
const showBans = ref(false);

/** Who is about to be banned, while the form is up. */
const banning = ref<{ sender: string } | null>(null);

/*
 * Bans somebody from this channel.
 *
 * The reason is required by the server and asked for here rather than
 * defaulted: a ban nobody can explain is a ban nobody can review, and the
 * person banned is entitled to it.
 */
async function banSender(sender: string, reason: string, hours?: number) {
  const username = shortName(sender);
  banning.value = null;

  try {
    const found = await api.get<{ people: { id: string; username: string }[] }>(
      `/api/search/everything?q=${encodeURIComponent(username)}&messages=false`,
    );

    const person = found.people.find(
      (candidate: { id: string; username: string }) => candidate.username === username,
    );
    if (!person) {
      error.value = $ts("room.couldNotFindToBan");
      return;
    }

    await roomsApi.banFromChannel(roomId.value, person.id, reason, hours);

    // Shown at once, so the moderator sees the result of what they just did
    // rather than having to go looking for it.
    showBans.value = true;
  } catch (cause) {
    error.value = isApiError(cause) ? cause.message : $ts("room.couldNotBan");
  }
}

/**
 * What the last press said, keyed by message, for the live region.
 *
 * Kept here rather than in the button row because the outcome arrives as an
 * event over the live connection rather than as the answer to the press — so
 * what a reader is told is what actually happened, not what the client assumed
 * would happen.
 */
const pressOutcome = ref<Record<string, string>>({});

/**
 * Presses a button on a message.
 *
 * The refusals are worth telling apart. A conflict means somebody has already
 * answered — including this person, from another tab — and saying "try again"
 * to that would be wrong. Anything else is worth retrying.
 */
async function pressAction(
  message: { id: string; actions: MessageAction[]; controlsVersion: number },
  name: string,
  value?: string,
) {
  const action = message.actions.find((one) => one.name === name);
  if (!action) return;

  try {
    // The version on screen goes with the press, so a program that has since
    // replaced these controls has the press refused rather than miscounted.
    await roomsApi.pressAction(props.roomId, message.id, name, {
      value,
      version: message.controlsVersion,
    });
    pressOutcome.value = {
      ...pressOutcome.value,
      [message.id]: $ts("room.actionTaken", { label: action.label }),
    };
  } catch (cause) {
    const conflict = isApiError(cause) && cause.status === 409;
    // Two different conflicts, told apart by what the server said: an answer
    // already given, or a question that changed while it was being answered.
    const changed = conflict && /changed/.test(cause.message);
    pressOutcome.value = {
      ...pressOutcome.value,
      [message.id]: changed
        ? $ts("integrations.controlsChanged")
        : conflict
          ? $ts("room.actionAlreadyAnswered")
          : $ts("room.actionFailed"),
    };
  }
}

/**
 * Programs' answers meant for this person alone, by the message they answer.
 *
 * Held only here: they are not part of the room's log and the server keeps no
 * copy, so leaving the conversation lets them go — which is what somebody
 * told "only you can see this" would expect.
 */
const privateReplies = ref<Record<string, PrivateReply[]>>({});

function dismissPrivate(messageId: string, replyId: string) {
  privateReplies.value = {
    ...privateReplies.value,
    [messageId]: (privateReplies.value[messageId] ?? []).filter((one) => one.id !== replyId),
  };
}

/** Every other room this person can post in, as forwarding destinations. */
const forwardableRooms = ref<Room[]>([]);

/** The readable text of a message, for the pinned list. */
function bodyOf(message: Message): string {
  const content = message.content as { body?: string } | undefined;
  return content?.body ?? "";
}

/**
 * Copies the selected messages as text.
 *
 * Attributed and in order, because a block of quoted lines with no names is
 * not something anybody can paste anywhere useful.
 */
async function copySelected() {
  const lines = visible.value
    .filter((message) => selected.value.has(message.id))
    .map((message) => `${nameAt(message.sender)}: ${message.body}`);

  try {
    await navigator.clipboard?.writeText(lines.join("\n"));
  } catch {
    // Clipboard access can be refused. Nothing is lost that the reader cannot
    // do by selecting the text themselves.
  }
  clearSelection();
}

/**
 * Forwards the selected messages to another conversation.
 *
 * One request each rather than one for all: each becomes its own message at
 * the destination, which is what keeps a forwarded conversation readable in
 * order rather than collapsed into one wall of quoted text.
 */
async function forwardTo(destination: string) {
  const ids = [...forwarding.value];
  forwarding.value = [];

  try {
    for (const id of ids) {
      await roomsApi.forward(roomId.value, id, destination);
    }
    clearSelection();
  } catch (cause) {
    error.value =
      isApiError(cause) && cause.status !== 412
        ? cause.message
        : $ts(isApiError(cause) ? "room.why.somebodyElse" : "room.couldNotForward");
  }
}

/** Files a report for a moderator to look at. */
async function submitReport(filing: { reason: string; detail: string }) {
  const message = reporting.value;
  reporting.value = null;
  if (!message) return;

  try {
    await roomsApi.report({
      room: roomId.value,
      eventId: message.id,
      reason: filing.reason,
      detail: filing.detail,
    });
    reported.value = true;
  } catch (cause) {
    error.value = isApiError(cause) ? cause.message : $ts("room.couldNotReport");
  }
}

const presenceByUser = ref<Record<string, Presence>>({});
const typingNow = ref<TypingPerson[]>([]);

/** People currently present in this room, for the header count. */
const onlineCount = computed(
  () => Object.values(presenceByUser.value).filter((p) => p.state === "online").length,
);

/** Whether this person has put typing away, among other parts of the interface. */
const { shows } = useInterfacePreferences();

/** Reads as "Amina is typing" or "Amina and Juma are typing". */
const typingLabel = computed(() => {
  if (!shows("typing")) return "";
  const names = typingNow.value.map((person) => person.displayName);
  if (names.length === 0) return "";
  if (names.length === 1) return $ts("room.typing", { names: names[0]! });
  if (names.length === 2) return $ts("room.typingTwo", { first: names[0]!, second: names[1]! });
  return $ts("room.typingCount", { count: names.length });
});

/** What the channel shows: its messages with their edits and deletions folded in. */
const { groups: removedFiles } = useRemovedFiles();
const visible = computed(() => foldMessages(messages.value, removedFiles));
const fileDeletion = useFileDeletion(mayDeleteAny);

/**
 * Runs of messages from one sender, so a run reads as one turn, with a call's
 * start and end, and its recording, as lines between them.
 */
const grouped = computed(() =>
  groupWithLines(visible.value, messages.value, (sender) => isOwnAddress(user.value, sender)),
);

/** Date headings between groups, so a long history stays navigable. */
function dayBreakBefore(index: number): string | null {
  const group = grouped.value[index];
  // A time that cannot be read is no day's.
  if (!group || Number.isNaN(Date.parse(group.at))) return null;

  const day = new Date(group.at).toDateString();
  const previousDay = index > 0 ? new Date(grouped.value[index - 1]!.at).toDateString() : null;
  if (day === previousDay) return null;

  const today = new Date().toDateString();
  const yesterday = new Date(Date.now() - 86_400_000).toDateString();
  if (day === today) return $ts("room.today");
  if (day === yesterday) return $ts("room.yesterday");
  return onDay(group.at);
}

const live = useLiveConnection({
  onEvent(eventRoomId, sequence, payload: LiveEventPayload) {
    if (eventRoomId !== roomId.value) return;
    if (payload.type === "call.started" || payload.type === "call.ended") {
      void refreshCall();
    }

    const arrived: Message = {
      id: payload.id,
      type: payload.type,
      sender: payload.sender,
      senderName: payload.senderName,
      sequence,
      content: payload.content,
      attachments: payload.attachments,
      removedFiles: payload.removedFiles,
      sentAt: new Date(payload.createdAt).toISOString(),
      redacted: payload.redacted,
      threadRoot: payload.threadRoot,
    };

    // A reply belongs to its thread, not the channel. Its arrival still
    // matters here: the thread's reply count, and what is new in it, change.
    if (payload.threadRoot) {
      applyEvent(arrived);
      void countRepliesSoon();
      return;
    }

    // The sender receives their own message twice: once as the response to
    // their request, once as a live frame.
    const following = atLatest.value;
    if (!applyEvent(arrived)) return;

    // Followed only by somebody at the end already: a reader who has scrolled
    // up keeps their place, and is told by the count on the way back down.
    if (following) followLatest();

    // Whoever wrote one has evidently stopped typing.
    void loadTyping();
  },

  onResync(eventRoomId) {
    // Too far behind to replay: refetch rather than leave a hole.
    if (eventRoomId === roomId.value) void refresh();
  },

  onPrivate(eventRoomId, reply) {
    if (eventRoomId !== roomId.value) return;
    privateReplies.value = {
      ...privateReplies.value,
      [reply.message]: [...(privateReplies.value[reply.message] ?? []), reply],
    };
  },

  // Who is in this conversation's call, for the bar that offers to join it.
  // The call itself — media and negotiation — is the call window's.
  onCallState: (state) => {
    if (state.roomId === roomId.value) roomCall.value = state.participants.length ? state : null;
  },
});

/*
 * This conversation's call, if there is one. A call's start or end arriving as
 * an event, or a change of conversation, is the cue to look again.
 */
const calling = useCall();
const roomCall = ref<Call | null>(null);
const { info: serverInfo, offers: serverOffers } = useServerInfo();
const callable = computed(
  () =>
    serverOffers("calls") &&
    calling.supported.value &&
    Boolean(room.value) &&
    !room.value?.homeServer &&
    !room.value?.archived,
);
const inThisCall = computed(() => Boolean(roomId.value && calling.isIn(roomId.value)));
async function refreshCall() {
  if (!callable.value) return;
  try {
    roomCall.value = await api.get<Call>(`/api/rooms/${roomId.value}/call`);
  } catch {
    roomCall.value = null;
  }
}
watch([callable, roomId], () => void refreshCall(), { immediate: true });

// Only what is for the conversation being looked at: the others load their own
// messages when somebody opens them. What sends them is useOutboxSending.
useEventListener(window, "baraza:sent", (event) => {
  const { roomId: to, sent } = (event as CustomEvent<{ roomId: string; sent: Message }>).detail;
  if (to === roomId.value && timeline.receive(sent) && atLatest.value) followLatest();
});

/** Whether the count beside this conversation is from before it was opened. */
let countIsOld = false;

/** Opens the conversation at its latest messages, or first of all where the address leads. */
async function load(arriving = false) {
  const move = place.start();
  loading.value = true;
  try {
    const opened = await roomsApi.get(roomId.value);
    // Somebody has moved to another conversation, or this is loading again:
    // a late answer must not be shown as that one's.
    if (!place.is(move)) return;
    room.value = opened;
    const latest = await timeline.latest();
    if (!place.is(move)) return;
    readTo.value = 0;
    countIsOld = true;
    // Kept so the next visit with no connection has something to show.
    lastSeen.keep(roomId.value, messages.value, room.value);
    // Current again, so the notice goes.
    showingLastSeen.value = null;
    await Promise.all([loadPresence(), loadTyping()]);
    if (!place.is(move)) return;
    markCaughtUp();
    // Subscribing from the channel's last position, which may be past the last
    // message shown, means a reconnection replays exactly what was missed.
    live.subscribe(roomId.value, latest);

    // Suppresses notifications for this conversation while it is on screen:
    // one about a message just watched arrive is pure interruption.
    sayIfInUse();
    void refreshThreadCounts();
    refreshReactions(true);
    void pins.refresh();
    void refreshUnreadHere();
    void loadForwardable();
  } catch (cause) {
    if (!place.is(move)) return;
    /*
     * An unreachable server is not a refused request.
     *
     * "Could not open this room" reads as a permission problem and sends
     * somebody looking for the wrong thing. Saying which of the two it was
     * costs one branch and saves that.
     */
    if (readFailure(cause) === "unreachable") {
      /*
        What this conversation looked like when the server was last reached.

        Shown rather than an empty room, and labelled rather than passed off as
        current: somebody replying to a stale timeline is answering a
        conversation that has moved on, which is worse than knowing they cannot
        see the latest.
      */
      const kept = lastSeen.of(roomId.value);
      if (kept) {
        messages.value = kept.messages;
        // The latest there was, with perhaps more before it: scrolling up asks,
        // and is answered once the server can be reached.
        hasOlder.value = kept.messages.length > 0;
        hasNewer.value = false;
        readTo.value = messages.value.at(-1)?.sequence ?? 0;
        // The conversation too, so the header names it rather than showing a
        // blank where the channel should be.
        if (kept.room) room.value = kept.room;
        showingLastSeen.value = kept.at;
      }

      error.value = kept ? null : $ts("room.offlineWillLoad");
    } else {
      error.value = isApiError(cause) ? cause.message : $ts("room.couldNotOpen");
    }
  } finally {
    if (place.is(move)) {
      loading.value = false;

      // At the bottom, where a conversation is normally resumed — and from
      // there to the message a search result names, if it did.
      await scrollToLatest();
      const here = place.is(move);
      place.end(move);
      if (here && arriving) await arrive();
    }
  }
}

/**
 * Reads again what is on screen, after something changed that no event says:
 * the latest, or for somebody reading back, the page around where they are.
 * That page is kept for reading offline only when asked, for what must not be
 * there any more: otherwise the latest is what belongs there.
 */
async function refresh(keeping = false) {
  void filesPanel.value?.reload();
  const here = roomId.value;
  try {
    if (!(await place.reread())) return void load();
    if (keeping && room.value && roomId.value === here) {
      lastSeen.keep(here, messages.value, room.value);
    }

    // All of it is accounted for: a reconnection asks for what came after.
    live.markRead(roomId.value, timeline.position());
    refreshReactions(true);
  } catch {
    say($ts("error.couldNotReach"));
  }
}

/*
 * Jumping to a message must also work when the room is already open.
 *
 * Searching from inside a conversation changes only the query, so the page is
 * never remounted and load() does not run again. The jump counter makes each
 * jump a distinct location, so asking for the same message twice still moves.
 */
watch(
  () => [route.query.at, route.query.thread, route.query.jump],
  () => void arrive(),
);

/**
 * Goes where the address leads: to a message, or a thread, which need not still
 * have the message; and into the message box, for somebody who pressed Reply.
 */
async function arrive() {
  const { at, thread, write } = route.query;
  const message = typeof at === "string" && at ? at : null;
  if (typeof thread === "string" && thread) openThread(thread, message);
  else if (message) await jumpTo(message);
  if (!write) return;
  await nextTick();
  (thread ? threadPanel.value : composer.value)?.focus();
}

/*
 * Reads this conversation's unread count, for the tab title.
 *
 * Read from the server rather than counted locally, because the count has to
 * survive a reload and agree with what every other client shows — a number the
 * tab invented would drift from the badge beside the channel name.
 */
async function refreshUnreadHere() {
  try {
    const counts = await roomsApi.unread();
    unreadHere.value = counts[roomId.value] ?? 0;
  } catch {
    // A title without a count is still a correct title.
  }
}

/** Rooms this person is in, other than the current one. */
async function loadForwardable() {
  try {
    const all = await roomsApi.list();
    forwardableRooms.value = all.filter(
      (candidate) => candidate.member && candidate.id !== roomId.value,
    );
  } catch {
    forwardableRooms.value = [];
  }
}

async function loadPresence() {
  try {
    const states = await roomsApi.presence(roomId.value);
    presenceByUser.value = Object.fromEntries(states.map((state) => [state.userId, state]));
  } catch {
    // Presence is decoration: failing to load it must not stop the
    // conversation being readable.
  }
}

async function loadTyping() {
  try {
    // Somebody writing a reply is typing in the thread, not here.
    typingNow.value = (await roomsApi.typing(roomId.value)).filter((person) => !person.threadRoot);
  } catch {
    // As above.
  }
}

/*
 * Asked again every few seconds while the conversation is on screen.
 *
 * Typing has no live frame, so without this the indicator only changed when
 * a message arrived — by which time the person had stopped typing. Not while
 * the tab is hidden, where nobody is watching for it.
 */
useIntervalFn(() => {
  if (room.value?.member && document.visibilityState === "visible") void loadTyping();
}, 3000);

/**
 * Records that everything shown has been read.
 *
 * Only once the latest is what is shown: from an old page, there are messages
 * after it that nobody has seen. The read position never moves backwards on
 * the server, so sending it from a view that is behind cannot resurface
 * messages already read elsewhere.
 *
 * What has been on the screen is another matter, and reported by itself: this
 * moves past older messages nobody has scrolled up to.
 *
 * None is sent for somebody who is only looking in, who has no position here.
 */
function markCaughtUp() {
  const latest = messages.value.at(-1)?.sequence;
  if (typeof latest !== "number" || hasNewer.value || latest <= readTo.value) return;

  readTo.value = latest;
  if (!room.value?.member) return;
  void roomsApi
    .markRead(roomId.value, latest)
    .then(() => {
      // Counted before the conversation was opened, and by nobody since.
      if (!countIsOld) return;
      countIsOld = false;
      void refreshRooms();
      void refreshUnreadHere();
    })
    .catch(() => {
      // Unread state is a convenience; failing to record it is not worth
      // interrupting the person.
    });
}

// Each message counts as seen once it has been on the screen, and once for each
// time the conversation is opened.
const seen = useSeen();
watch(roomId, () => seen.open(), { immediate: true, flush: "sync" });
onBeforeUnmount(seen.send);
const noteArrival = useInSight(
  timelineElement,
  roomId,
  () => (room.value?.member && !loading.value ? visible.value : []),
  // Scrolled there again: a list in a hidden tab cannot be, so what arrived
  // meanwhile may be below.
  () => {
    if (atLatest.value && !loading.value) followLatest();
  },
);

/** The last position read to, here and now. */
const readTo = ref(0);
/** New messages below what is on screen, whether held back or only out of view. */
const unseen = computed(
  () =>
    timeline.waiting.value +
    visible.value.filter(
      (message) => message.sequence > readTo.value && !isOwnAddress(user.value, message.sender),
    ).length,
);

watch(
  atLatest,
  () => {
    // Measured again: a page added at the end leaves the reader short of it.
    measure();
    if (atLatest.value && !loading.value) markCaughtUp();
  },
  { flush: "post" },
);

/** Asks for the reactions on what is shown: all of it, or what is new to it. */
function refreshReactions(all = false) {
  const ids = visible.value.map((message) => message.id);
  void reactions.refresh(all ? ids : ids.filter((id) => !(id in reactions.byEvent.value)));
}

const { say } = useNotice();
/** What a screen reader is told on arriving somewhere in the conversation. */
const arrivedAt = ref("");

// Once for each, as it is found not to have gone.
watch([roomId, notSent], ([here, now], [was, before]) => {
  if (here !== was) return;
  const known = new Set(before.map(({ clientToken }) => clientToken));
  const message = now.findLast(({ clientToken }) => !known.has(clientToken));
  if (message) arrivedAt.value = `${labelOf(message)}: ${inShort(message)}`;
});

function announce(message: { sender: string; senderName?: string; body: string } | undefined) {
  if (message) {
    arrivedAt.value = `${message.senderName || nameAt(message.sender)}: ${plainText(message.body)}`;
  }
}

/**
 * Shows a message of the channel's, reading the page around it when it is not
 * loaded. False when it is not there, and then nothing has moved.
 */
async function showInChannel(eventId: string, during?: number): Promise<boolean> {
  const move = during ?? (await place.next());
  try {
    if (await show(eventId)) return true;
    if (!place.is(move)) return true;
    const found = await timeline.around(eventId);
    // Overtaken by another move, which is the one with something to say.
    if (!place.is(move)) return true;
    if (!found) return false;
    refreshReactions(true);
    return await show(eventId);
  } finally {
    place.end(move);
  }
}

/**
 * Goes to a message, wherever in the conversation it is: on screen, in a
 * thread, or on a page not loaded. One that is gone, or that the reader may
 * not see, is said to be gone and leaves them where they were.
 */
async function jumpTo(eventId: string) {
  const move = await place.next();
  try {
    if (!(await show(eventId))) {
      if (!place.is(move)) return;
      const root = await threadOf(eventId);
      if (!place.is(move)) return;
      if (root) return openThread(root, eventId);
      if (!(await showInChannel(eventId, move))) return say($ts("room.messageGone"));
    }
    if (place.is(move)) announce(visible.value.find((message) => message.id === eventId));
  } catch {
    if (place.is(move)) say($ts("error.couldNotReach"));
  } finally {
    place.end(move);
  }
}

/*
 * The thread a reply is in. A search result, a pin or a notification can name
 * a reply, which is not in the channel's list; asking for the thread of one
 * answers with the thread it belongs to.
 */
async function threadOf(eventId: string): Promise<string | undefined> {
  try {
    const { root } = await roomsApi.thread(roomId.value, eventId);
    return root.id === eventId ? undefined : root.id;
  } catch (cause) {
    if (readFailure(cause) === "refused") return undefined;
    throw cause;
  }
}

/** Returns to the latest messages, from an old page or from further up. */
async function backToLatest() {
  const away = !atLatest.value;
  const move = await place.next();
  try {
    if (hasNewer.value) {
      await timeline.latest();
      if (!place.is(move)) return;
      refreshReactions(true);
    }
    await scrollToLatest();
    if (!place.is(move)) return;
    markCaughtUp();
    if (away) announce(visible.value.at(-1));
  } catch {
    if (place.is(move)) say($ts("error.couldNotReach"));
  } finally {
    place.end(move);
  }
}

/** Keeps a reader at the end there, with what has just been added read. */
function followLatest() {
  void scrollToLatest();
  markCaughtUp();
  noteArrival();
}

/**
 * Where an event goes once it exists: the channel's list, or the open thread.
 *
 * Everything that produces an event comes through here — a live frame, a
 * message sent, an edit or deletion just made — so a reply edited from the
 * thread updates the thread rather than vanishing into the channel's list,
 * where nothing would show it. The thread is told of everything and keeps
 * what concerns it, which includes an edit to its root. Returns whether the
 * channel's list took it.
 */
function applyEvent(event: Message): boolean {
  if (event.type === "message.deleted" && event.content.redacts) {
    lastSeen.discard(event.content.redacts);
  }
  threadPanel.value?.receive(event);
  filesPanel.value?.receive(event);
  if (event.threadRoot) return false;
  return timeline.receive(event);
}

/**
 * Sends what the composer holds.
 *
 * One that does not go is kept in the conversation, so the box clears either
 * way: to go when the server can be reached, or marked as not sent. The box may
 * hold the next message by then.
 */
async function sendMessage(message: {
  body: string;
  attachmentIds: string[];
  files: Attachment[];
  clientToken: string;
}) {
  error.value = null;
  const { body, attachmentIds, files, clientToken } = message;
  // The reader may be in another conversation by the time it is answered, or
  // somebody else on another server.
  const to = roomId.value;
  const { address: author, id: account } = user.value ?? {};
  const remote = Boolean(room.value?.homeServer);
  const queued = { clientToken, roomId: to, body, attachmentIds, files, author, account, remote };

  // Behind those that wait to be sent here, so that they arrive as written.
  if (waiting.value.length) {
    outbox.keep(queued);
    void sending.send();
    showHeld();
    return;
  }

  try {
    // A room hosted elsewhere assigns the message its position and sends it
    // back, files and all, so nothing is added to the list here.
    if (remote) await roomsApi.sendRemote(to, body, attachmentIds);
    else {
      const sent = await roomsApi.send(to, body, clientToken, attachmentIds);
      live.markRead(to, sent.sequence);
      if (to === roomId.value) applyEvent(sent);
    }
    // Sending is asking to be where the message is.
    if (to === roomId.value) void backToLatest();
    // The server is there, so what waited for it can go.
    void sending.send();
  } catch (cause) {
    outbox.keep(queued, cause);
    if (to !== roomId.value) return;
    showHeld(notSent.value.find((message) => message.clientToken === clientToken));
  }
}

/** Shows what is held below the latest messages, which an old page does not reach. */
function showHeld(refused?: Queued) {
  if (hasNewer.value) say(refused ? labelOf(refused) : $ts("room.waitingToSend"));
  else void scrollToLatest();
}

/** Files dropped anywhere on the conversation go into the message being written. */
const { isOverDropZone } = useDropZone(section, {
  checkValidity: (items) => [...items].some((item) => item.kind === "file"),
  onDrop: (files) => {
    if (files?.length && room.value?.member && !room.value.archived)
      composer.value?.addFiles(files);
  },
});

/** Whether the message being edited has words, or is only a file. */
let hadWords = true;
function startEditing(message: { id: string; body: string }) {
  hadWords = Boolean(message.body);
  editing.value = message.id;
  editDraft.value = message.body;
}

async function saveEdit(messageId: string) {
  const body = editDraft.value.trim();
  if (!body) {
    // A file sent without words goes on as it was.
    if (!hadWords) editing.value = null;
    return;
  }

  try {
    const edit = await roomsApi.edit(roomId.value, messageId, body);
    applyEvent(edit);
    editing.value = null;
  } catch (cause) {
    error.value = isApiError(cause) ? cause.message : $ts("room.couldNotSaveEdit");
  }
}

/**
 * Builds the menu for a message.
 *
 * Only what this person may actually do: offering an action that will be
 * refused is worse than not offering it, because the refusal arrives after
 * they have already decided.
 */
function menuFor(
  message: {
    id: string;
    body: string;
    removed: boolean;
    attachments?: Attachment[];
    lifetime?: MessageLifetime;
  },
  mine: boolean,
  sender: string,
  inThread = false,
): MenuItem[] {
  const items: MenuItem[] = [];

  if (!message.removed) {
    items.push({
      label: $ts("room.copyText"),
      icon: Copy,
      action: () => navigator.clipboard?.writeText(message.body),
    });
  }

  if (!mine && !message.removed && translation.available.value) {
    const showing = translation.showsTranslation(message.id, roomId.value, false);
    items.push({
      label: showing ? $ts("translation.showOriginal") : $ts("translation.translate"),
      icon: Languages,
      action: () => translation.toggle(roomId.value, message.id, message.body, false),
    });
  }

  if (room.value?.member && !message.removed) {
    // In a thread already, a reply goes in the box below it.
    if (!inThread) {
      items.push({
        label: $ts("room.replyInThread"),
        icon: MessageSquareText,
        action: () => openThread(message.id),
      });
    }
    items.push({
      label: $ts("room.forward"),
      icon: Forward,
      action: () => {
        forwarding.value = [message.id];
      },
    });
    items.push({
      label: pins.pinnedIds.value.has(message.id) ? $ts("room.unpin") : $ts("room.pinToChannel"),
      icon: Pin,
      action: () => togglePin(message.id),
    });
    // Picking several is for the channel's list, where the bar acting on
    // them is.
    if (!inThread) {
      items.push({
        label: $ts("room.select"),
        icon: CheckSquare,
        action: () => toggleSelected(message.id),
      });
    }
  }

  // Turning what was said into tracked work, for anybody who can read it —
  // whether they may file anywhere is the form's to find out.
  const fileIssue = issueLinks.menuItem(message);
  if (fileIssue) items.push(fileIssue);

  /*
   * When this message expires.
   *
   * Its sender's to set, or a moderator's on anybody's. Offered only while the
   * message is readable: putting a lifetime on something already gone would
   * do nothing, and offering it would suggest otherwise.
   */
  if ((mine || can("moderation.review")) && !message.removed) {
    items.push({
      label: message.lifetime ? $ts("room.changeWhenItExpires") : $ts("room.expireThisMessage"),
      icon: Timer,
      action: () => {
        expiring.value = { id: message.id, current: message.lifetime };
      },
    });
  }

  /*
   * Marking media sensitive, offered on any message carrying files that this
   * person may mark: their own, or anybody's for a moderator.
   *
   * One control for the whole message rather than one per file. A message is
   * usually four photographs from the same moment, and marking them
   * individually is four decisions where somebody meant to make one.
   */
  // Whether this person may mark is a fact about the message, not about each
  // file: they either sent it or they moderate.
  const markable = mine || can("moderation.review") ? (message.attachments ?? []) : [];

  if (markable.length && !message.removed) {
    // A moderator cannot lift their own mark from here without seeing which
    // it is, so the label follows what is currently true of the message.
    const anyCovered = markable.some((attachment) => markOf(attachment).sensitive);

    // Somebody who is not a moderator cannot lift a moderator's mark, so the
    // control is not offered when that is all there is to lift.
    const theirsToLift =
      can("moderation.review") ||
      markable.some((attachment) => markOf(attachment).sensitiveSource !== "moderator");

    if (!anyCovered || theirsToLift) {
      items.push({
        label: anyCovered ? $ts("room.unmarkAsSensitive") : $ts("room.markAsSensitive"),
        icon: anyCovered ? Eye : EyeOff,
        action: () => setSensitive(message.id, markable, !anyCovered),
      });
    }
  }

  // Reporting somebody else's message, never one's own: there is nothing to
  // tell a moderator about a message you wrote and can delete yourself.
  if (!mine && !message.removed) {
    items.push({
      label: $ts("room.report"),
      icon: Flag,
      action: () => {
        reporting.value = { id: message.id, body: message.body };
      },
    });

    // Blocking the person, which is a personal boundary rather than a report:
    // nobody is told, least of all them.
    items.push({
      label: $ts("room.blockPerson", { who: nameAt(sender) }),
      icon: UserX,
      destructive: true,
      action: () => {
        blocking.value = { sender };
      },
    });

    // Banning, which is a moderator's decision rather than a personal one, so
    // it appears only for whoever holds that authority.
    if (can("moderation.restrict")) {
      items.push({
        label: $ts("room.banPersonFromChannel", { who: nameAt(sender) }),
        icon: ShieldOff,
        destructive: true,
        action: () => {
          banning.value = { sender };
        },
      });
    }
  }

  if (!message.removed) items.push(...fileDeletion.menuItems(message, mine));

  // Nobody changes what they said in a conversation they have left.
  if (mine && room.value?.member && !message.removed) {
    items.push({ label: $ts("action.edit"), icon: Pencil, action: () => startEditing(message) });
  }

  if (((mine && room.value?.member) || mayDeleteAny.value) && !message.removed) {
    items.push({
      label: $ts("room.deleteMessage"),
      icon: Trash2,
      destructive: true,
      action: () => confirmDelete(message),
    });
  }

  return items;
}

/*
 * Pins or unpins a message.
 *
 * Pinning speaks for the room rather than the person, so the server requires a
 * permission for it. A refusal is reported rather than swallowed: somebody who
 * clicked pin and saw nothing happen would click it again.
 */
/**
 * Marks or unmarks a message's files as sensitive.
 *
 * Each file is a separate request, since the server governs each one
 * individually — a moderator's mark on one of four does not decide the other
 * three. Failures are per file too: three succeeding and one being refused is
 * a real outcome, and treating it as total failure would hide the three.
 */
/**
 * Gives a message a lifetime, or shortens the one it has.
 *
 * The server refuses anything longer, and says so — which is reported rather
 * than swallowed, because somebody who tried to extend one needs to know it
 * did not happen.
 */
async function setLifetime(messageId: string, lifetime: { kind: string; seconds?: number }) {
  expiring.value = null;
  try {
    await api.put(
      `/api/rooms/${roomId.value}/messages/${encodeURIComponent(messageId)}/lifetime`,
      lifetime,
    );
    await Promise.all([refresh(), threadPanel.value?.reload()]);
  } catch (cause) {
    error.value = isApiError(cause) ? cause.message : $ts("room.expiryRefused");
  }
}

async function setSensitive(messageId: string, files: { id: string }[], sensitive: boolean) {
  const marked = await Promise.allSettled(
    files.map(async ({ id }) => {
      const file = await api.put<Attachment>(`/api/attachments/${id}/sensitive`, { sensitive });
      marks.note({
        eventId: messageId,
        attachmentId: id,
        sensitive: Boolean(file.sensitive),
        sensitiveSource: file.sensitiveSource,
      });
    }),
  );
  if (marked.some(({ status }) => status === "rejected")) {
    error.value = sensitive ? $ts("room.couldNotMark") : $ts("room.couldNotUnmark");
  }
}

/*
 * How long messages here last, in words rather than seconds.
 *
 * Rounded to the unit somebody thinks in: "7 days" rather than "604800
 * seconds". Empty when nothing expires, so the header says nothing rather than
 * saying "kept forever" — the absence of a warning is the ordinary case and
 * should not need reading.
 */
const retentionLabel = computed(() => {
  const seconds = room.value?.retentionSeconds ?? 0;
  if (seconds <= 0) return "";

  const units: [number, string][] = [
    [86400, "Day"],
    [3600, "Hour"],
    [60, "Minute"],
  ];

  for (const [size, name] of units) {
    if (seconds >= size) {
      const count = Math.round(seconds / size);
      return $ts(`room.kept${name}${count === 1 ? "" : "s"}`, { count });
    }
  }
  return $ts("room.keptSeconds", { count: seconds });
});

async function togglePin(messageId: string) {
  try {
    if (pins.pinnedIds.value.has(messageId)) {
      await pins.unpin(messageId);
    } else {
      await pins.pin(messageId);
    }
  } catch (cause) {
    error.value = isApiError(cause)
      ? cause.requiredPermission
        ? $ts("room.noPinPermission")
        : cause.message
      : $ts("room.couldNotPin");
  }
}

/*
 * Stops claiming to be watching when the window is not the one in use.
 *
 * A tab left open on a conversation is not somebody reading it, and nor is a
 * window beside the one they are working in. Without this, a laptop open on one
 * channel would silently swallow its notifications for as long as it stayed
 * open.
 */
function sayIfInUse() {
  live.viewing(document.hidden || !document.hasFocus() ? null : roomId.value);
}

onMounted(() => {
  document.addEventListener("visibilitychange", sayIfInUse);
  window.addEventListener("blur", () => live.viewing(null));
  window.addEventListener("focus", sayIfInUse);
});

onBeforeUnmount(() => {
  document.removeEventListener("visibilitychange", sayIfInUse);
  window.removeEventListener("focus", sayIfInUse);
  // Leaving the page is no longer watching anything.
  live.viewing(null);
});

/** Asks before deleting, since a deleted message cannot be brought back. */
function confirmDelete(message: { id: string; body: string }) {
  pendingDelete.value = { id: message.id, body: message.body };
}

async function remove(messageId: string, withReplies: boolean) {
  pendingDelete.value = null;
  try {
    const deletion = await roomsApi.remove(roomId.value, messageId, withReplies);
    if (deletion) applyEvent(deletion);
    // Gone from here only, or already gone, with no event to say so.
    else {
      lastSeen.discard(messageId);
      await Promise.all([refresh(), threadPanel.value?.reload()]);
    }
  } catch (cause) {
    error.value = isApiError(cause) ? cause.message : $ts("room.couldNotDelete");
  }
  // Some of the replies may have gone even where the rest could not.
  void countRepliesSoon();
}

async function join() {
  try {
    /*
     * A room hosted elsewhere is joined by asking that server, through ours.
     *
     * The refusal, when there is one, comes from a server we do not control —
     * so it is shown as it arrived rather than replaced with a guess about
     * what went wrong.
     */
    if (room.value?.homeServer) {
      await roomsApi.joinRemote(roomId.value);
      room.value = await roomsApi.get(roomId.value);
    } else {
      room.value = await roomsApi.join(roomId.value);
    }
    await refreshRooms();
  } catch (cause) {
    error.value = isApiError(cause) ? cause.message : $ts("room.couldNotJoin");
  }
}

/*
 * Opens a thread beside the channel, and brings its root into view.
 *
 * The panel shows the message it is about, but the channel behind it stays
 * where it was — so a reply opened from a count near the top left the
 * conversation showing an unrelated part of itself.
 */
function openThread(messageId: string, highlight: string | null = null) {
  filesOpen.value = false;
  openThreadId.value = messageId;
  threadHighlight.value = highlight;
  // The thread is what was asked for, and it says what is wrong with itself:
  // a root that cannot be shown behind it is not worth a word of its own.
  void showInChannel(messageId).catch(() => {});
}

/** Refreshes reply counts after posting in a thread. */
async function refreshThreadCounts() {
  try {
    threadSummaries.value = await roomsApi.threadSummaries(roomId.value);
  } catch {
    // Counts are decoration on a timeline that has already loaded. Losing them
    // is not worth an error over what is otherwise a working conversation.
  }
}

/** The username in a local address, which is what finds the person to block or ban. */
function shortName(address: string): string {
  return address.split("@")[0] ?? address;
}

function when(value: string): string {
  return atTime(value);
}

/*
 * What every message here can have done to it — the channel's and the open
 * thread's alike, since a reply is a message.
 */
provideMessageContext({
  roomId,
  member: computed(() => Boolean(room.value?.member)),
  selfAddress: computed(() => user.value?.address ?? ""),
  menuFor,
  contextMenu,
  openThread: (messageId) => openThread(messageId),
  threadSummary: (messageId) => threadSummaries.value[messageId],
  pinnedIds: pins.pinnedIds,
  issuesFor: issueLinks.forMessage,
  editing,
  editDraft,
  startEditing,
  saveEdit,
  confirmDelete,
  mayDeleteFiles: fileDeletion.mayDelete,
  askToDeleteFile: fileDeletion.ask,
  pressAction,
  pressOutcome,
  privateReplies,
  dismissPrivate,
  selecting,
  selected,
  toggleSelected,
});

/**
 * Reply counts are stale: a thread was read, or something in one changed. Asked
 * for once when many change together, as when a whole thread is deleted.
 */
const countRepliesSoon = useDebounceFn(() => void refreshThreadCounts(), 300, { maxWait: 1000 });

watch(roomId, () => {
  // A thread belongs to its conversation; moving to another closes it. So do
  // its files.
  openThreadId.value = null;
  filesOpen.value = false;
  showingCode.value = false;
});
watch(roomId, () => load(true), { immediate: true });

defineExpose({ jumpTo });
</script>

<template>
  <div class="flex min-h-0 flex-1">
    <!-- Out of reach behind the files where they fill the screen. -->
    <section
      ref="section"
      class="relative flex min-w-0 flex-1 flex-col"
      :inert="filesOpen && narrow"
    >
      <header class="flex h-12 shrink-0 items-center gap-2 border-b px-3 md:gap-3 md:px-4">
        <!-- Only where the sidebar is a drawer. On a wide screen the channel
             list is already visible and a button to reveal it would do
             nothing. -->
        <Button
          variant="ghost"
          size="icon"
          class="relative shrink-0 before:absolute before:-inset-1.5 md:hidden"
          :label="$ts('nav.channels')"
          @click="navigationOpen = true"
        >
          <Menu class="size-4" />
        </Button>

        <Avatar v-if="room?.kind === 'direct'" :name="title" size="sm" class="shrink-0" />
        <component
          :is="room?.visibility === 'private' ? Lock : Hash"
          v-else
          class="size-4 shrink-0 text-muted-foreground"
        />

        <div class="min-w-0">
          <h1 class="flex items-center gap-1.5 truncate text-sm leading-tight font-semibold">
            <span class="truncate">{{ title }}</span>
            <BellOff
              v-if="room?.member && notificationPreferences.of(roomId).muted"
              class="size-3.5 shrink-0 text-muted-foreground"
              :aria-label="$ts('conversation.isMuted')"
            />
          </h1>
          <p v-if="room?.topic" class="truncate text-xs leading-tight text-muted-foreground">
            {{ room.topic }}
          </p>
        </div>

        <!-- Which server holds this room, when it is not this one.

             Worth saying rather than hiding: a room hosted elsewhere is
             unavailable when that server is down, even though this one is
             running perfectly, and somebody meeting that for the first time
             deserves to have been told where the room actually lives. -->
        <Teleport :to="statusLine" :disabled="!narrow || !statusLine">
          <span
            v-if="room?.homeServer"
            class="flex shrink-0 items-center gap-1.5 rounded-full bg-muted px-2 py-0.5 text-xs text-muted-foreground"
            :title="$ts('room.hostedElsewhereHint', { server: room.homeServer })"
          >
            <Globe class="size-3" aria-hidden="true" />
            {{ room.homeServer }}
          </span>
        </Teleport>

        <div class="ml-auto flex shrink-0 items-center gap-3 text-xs">
          <!-- The retention policy, said where somebody about to type can see
               it. A conversation that quietly deletes itself is one people say
               things in they would not have said knowing. -->
          <Teleport :to="statusLine" :disabled="!narrow || !statusLine">
            <span
              v-if="retentionLabel"
              class="flex items-center gap-1.5 text-muted-foreground"
              :title="
                room?.retentionFromChannel
                  ? $ts('room.channelRetention')
                  : $ts('room.serverRetention')
              "
            >
              <Clock class="size-3.5" />
              <span>{{ retentionLabel }}</span>
            </span>
          </Teleport>

          <!-- Gives its place to the name of the conversation on a phone. -->
          <span
            v-if="onlineCount > 0"
            class="flex items-center gap-1.5 text-muted-foreground max-sm:hidden"
            :title="$ts('room.onlineCount', { count: onlineCount })"
          >
            <span class="size-1.5 rounded-full bg-success" />
            <span class="tabular">{{ onlineCount }}</span>
          </span>

          <!-- Only worth a person's attention when it is not working. -->
          <Teleport :to="statusLine" :disabled="!narrow || !statusLine">
            <span
              v-if="live.state.value !== 'connected'"
              class="flex items-center gap-1.5 text-warning"
            >
              <Spinner v-if="live.state.value === 'reconnecting'" size="sm" />
              <span v-else class="size-1.5 rounded-full bg-warning" />
              {{
                live.state.value === "reconnecting" ? $t("room.reconnecting") : $t("room.offline")
              }}
            </span>
          </Teleport>

          <Button
            v-if="callable && !roomCall && !inThisCall"
            variant="ghost"
            size="icon"
            class="relative before:absolute before:-inset-1.5"
            :label="$ts('calls.start')"
            :title="$ts('calls.start')"
            :disabled="calling.joining.value"
            @click="calling.join(roomId, false, { ring: room?.kind === 'direct' })"
          >
            <Phone class="size-3.5" />
          </Button>
          <Button
            v-if="callable && !roomCall && !inThisCall"
            variant="ghost"
            size="icon"
            class="relative before:absolute before:-inset-1.5"
            :label="$ts('calls.startVideo')"
            :title="$ts('calls.startVideo')"
            :disabled="calling.joining.value"
            @click="calling.join(roomId, true, { ring: room?.kind === 'direct' })"
          >
            <Video class="size-3.5" />
          </Button>

          <LazyCallUnavailable
            v-if="serverOffers('calls') && room && !room.homeServer && !calling.supported.value"
          />

          <!-- Drawn as its neighbours are, and answering a finger all round. -->
          <Button
            v-if="room?.member && !narrow"
            ref="filesButton"
            data-tour="files"
            variant="ghost"
            size="icon"
            class="relative before:absolute before:-inset-1.5"
            :label="$ts('files.title')"
            :aria-expanded="filesOpen"
            @click="toggleFiles"
          >
            <Folder class="size-3.5" />
          </Button>

          <TranslationRoomToggle v-if="!narrow" :room-id="roomId" />

          <Teleport :to="statusLine" :disabled="!narrow || !statusLine">
            <CrashGuard away @failed="returnFocus()">
              <ChannelSettings
                ref="channelSettings"
                :room="room"
                :events="messages"
                :hide-button="narrow"
                @changed="room = $event"
                @closed="narrow && returnFocus()"
              />
            </CrashGuard>
          </Teleport>

          <!-- The reader's own choices about this conversation: pinning it,
               how much to hear from it, and what is waiting to be sent. -->
          <Button
            v-if="room"
            ref="menuButton"
            variant="ghost"
            size="icon"
            class="relative before:absolute before:-inset-1.5"
            aria-haspopup="menu"
            data-conversation-menu
            :data-tour="
              room.member && !loading ? (narrow ? 'files options' : 'options') : undefined
            "
            :label="$ts('conversation.optionsFor', { name: title })"
            :title="$ts('conversation.options')"
            @click="openConversationMenu"
          >
            <MoreHorizontal class="size-3.5" />
          </Button>

          <!-- Only for whoever moderates: a ban that can only be issued is a
               ban nobody reverses, so the way back in lives beside it. -->
          <Button
            variant="ghost"
            size="icon"
            v-if="can('moderation.restrict') && !narrow"
            :label="showBans ? $ts('room.hideBans') : $ts('room.showBans')"
            :title="showBans ? $ts('room.hideBans') : $ts('room.showBans')"
            @click="showBans = !showBans"
          >
            <ShieldOff class="size-3.5" />
          </Button>
        </div>
      </header>

      <!-- On a phone the header has room for the name and little else, so what
           it says about the conversation goes under it, when there is any. -->
      <div
        ref="statusLine"
        class="flex shrink-0 flex-wrap items-center gap-x-3 gap-y-1 border-b px-3 py-1.5 text-xs empty:hidden md:hidden"
      />

      <div v-if="showBans" data-panel class="shrink-0 border-b bg-muted/10 px-4 py-3">
        <ChannelBans :room-id="roomId" />
      </div>

      <CallBanner v-if="callable" :room-id="roomId" :call="roomCall" />

      <!-- The channel's next event, where the server offers events. -->
      <LazyEventsChannelStrip
        v-if="serverOffers('events') && room?.kind === 'channel'"
        :channel-id="roomId"
      />

      <!-- What the channel has marked as important, collapsed to one line: a
           list of pinned messages above every conversation would push the
           conversation itself off the screen. -->
      <button
        v-if="pins.pinned.value.length"
        type="button"
        class="flex w-full shrink-0 cursor-pointer items-center gap-2 border-b bg-muted/30 px-4 py-1.5 text-left text-xs transition-colors hover:bg-muted/50"
        @click="showPinned = !showPinned"
      >
        <Pin class="size-3.5 shrink-0 text-muted-foreground" />
        <span class="truncate text-muted-foreground">
          {{
            pins.pinned.value.length === 1
              ? $t("room.onePinned")
              : $t("room.manyPinned", { count: pins.pinned.value.length })
          }}
        </span>
        <ChevronDown
          class="ml-auto size-3.5 shrink-0 text-muted-foreground transition-transform"
          :class="showPinned && 'rotate-180'"
        />
      </button>

      <div v-if="showPinned && pins.pinned.value.length" class="shrink-0 border-b bg-muted/10">
        <ul class="max-h-40 overflow-y-auto p-2">
          <li v-for="item in pins.pinned.value" :key="item.message.id">
            <button
              type="button"
              class="flex w-full cursor-pointer items-start gap-2 rounded-lg px-2 py-1.5 text-left transition-colors hover:bg-accent"
              @click="jumpTo(item.message.id)"
            >
              <Avatar
                :address="item.message.sender"
                :name="item.message.senderName || nameAt(item.message.sender)"
                size="sm"
                class="mt-0.5 shrink-0"
              />
              <span class="min-w-0 flex-1">
                <span class="block truncate text-xs font-medium">
                  {{ item.message.senderName || nameAt(item.message.sender) }}
                </span>
                <span class="block truncate text-xs text-muted-foreground">
                  {{ plainText(bodyOf(item.message)) }}
                </span>
              </span>
            </button>
          </li>
        </ul>
      </div>

      <!-- Acting on several messages at once. Appears only while something is
           selected, so it costs nothing the rest of the time. -->
      <div
        v-if="selecting"
        class="flex shrink-0 items-center gap-2 border-b bg-accent/40 px-4 py-2 text-xs"
      >
        <span class="font-medium">
          {{
            selected.size === 1
              ? $t("room.oneMessageSelected")
              : $t("room.messagesSelected", { count: selected.size })
          }}
        </span>
        <Button variant="ghost" class="h-7 px-2" @click="forwarding = [...selected]">
          <Forward class="size-3.5" />
          {{ $t("room.forward") }}
        </Button>
        <Button variant="ghost" class="h-7 px-2" @click="copySelected">
          <Copy class="size-3.5" />
          {{ $t("action.copy") }}
        </Button>
        <Button variant="ghost" class="ml-auto h-7 px-2" @click="clearSelection">
          {{ $t("action.cancel") }}
        </Button>
      </div>

      <p
        v-if="error"
        class="shrink-0 border-b bg-destructive/10 px-4 py-2 text-sm text-destructive"
        role="alert"
      >
        {{ error }}
      </p>

      <!-- What a pull is doing, so the gesture is not silent. A pull with no
           feedback reads as the page failing to scroll. -->
      <div
        v-if="pull.distance.value > 0 || pull.refreshing.value"
        class="flex shrink-0 items-center justify-center gap-2 overflow-hidden text-xs text-muted-foreground transition-[height]"
        :style="{ height: `${pull.refreshing.value ? 32 : Math.min(pull.distance.value, 48)}px` }"
        aria-live="polite"
      >
        <Spinner v-if="pull.refreshing.value" class="size-3.5" />
        <span>{{ pull.refreshing.value ? $t("room.refreshing") : $t("room.pullToRefresh") }}</span>
      </div>

      <!-- What is on screen was true when the server was last reached, and is
           not being updated. Said plainly, because somebody replying to a
           stale conversation is answering something that has moved on. -->
      <div
        v-if="showingLastSeen"
        class="flex shrink-0 items-center justify-center gap-1.5 bg-warning/10 px-4 py-1.5 text-xs text-warning"
        role="status"
      >
        <CloudOff class="size-3.5 shrink-0" />
        <span>{{
          $t("room.showingAsItWas", { when: when(new Date(showingLastSeen).toISOString()) })
        }}</span>
      </div>

      <!-- Focusable from code only: somebody returning to the latest lands
           here, since the button that brought them goes. -->
      <div
        ref="timelineElement"
        class="flex-1 overflow-y-auto px-4 py-4 outline-none [overflow-anchor:none]"
        tabindex="-1"
        :aria-busy="loading || loadingMore"
        v-bind="chatLook"
      >
        <!-- Shaped like the messages it stands in for, so the layout does not
             jump when the real thing arrives. -->
        <div v-if="loading" class="space-y-5">
          <div v-for="n in 4" :key="n" class="flex gap-2.5">
            <Skeleton class="size-8 shrink-0 rounded-[0.5rem]" />
            <div class="min-w-0 flex-1 space-y-1.5">
              <Skeleton class="h-3 w-24" />
              <Skeleton class="h-4" :style="{ width: `${45 + ((n * 17) % 45)}%` }" />
            </div>
          </div>
        </div>

        <div
          v-else-if="grouped.length === 0 && !hasOlder && !hasNewer && !held.length"
          class="grid h-full place-items-center text-center"
        >
          <div data-on-ground>
            <span class="mx-auto grid size-10 place-items-center rounded-xl bg-muted">
              <Hash class="size-4 text-muted-foreground" />
            </span>
            <p class="mt-3 text-sm font-medium">{{ $t("room.startOf") }} {{ title }}</p>
            <p class="mt-0.5 text-xs text-muted-foreground">
              {{ room?.member ? $t("room.sendFirstMessage") : $t("room.joinToTakePart") }}
            </p>
          </div>
        </div>

        <div v-else ref="timelineContent" class="space-y-3">
          <!-- The same height either way, so what is below does not shift. -->
          <div class="grid h-6 place-items-center text-xs text-muted-foreground">
            <Spinner v-if="hasOlder && loadingMore" class="size-4" data-on-ground />
            <p v-else-if="!hasOlder" data-on-ground>{{ $t("room.beginning") }}</p>
          </div>

          <!-- Keyed by the first message, not by place: a page added above
               must not have every run below it drawn again. -->
          <template
            v-for="(group, index) in grouped"
            :key="'line' in group ? group.line.id : group.items[0]!.id"
          >
            <!-- A dated rule, so scrolling back through history stays
                 oriented. -->
            <Separator v-if="dayBreakBefore(index)" :label="dayBreakBefore(index)!" />
            <CrashGuard v-if="'line' in group" line>
              <TimelineCallLine :line="group.line" />
            </CrashGuard>
            <TimelineGroup v-else :run="group" :reactions="reactions" />
          </template>

          <!-- What the server refused, or may not have had. It stays until
               whoever wrote it sends it again or deletes it. -->
          <MessageGroup v-if="notSent.length" mine class="gap-2">
            <div
              v-for="message in notSent"
              :key="message.clientToken"
              class="flex max-w-full flex-col items-end gap-1"
              role="group"
              :aria-label="`${labelOf(message)}: ${inShort(message)}`"
              data-not-sent
              data-on-ground
            >
              <Bubble variant="mine" align="end">
                <MessageBody v-if="message.body" :body="message.body" />
                <span v-if="message.attachmentIds.length" class="flex items-center gap-1 text-xs">
                  <Paperclip class="size-3" aria-hidden="true" />
                  {{
                    message.attachmentIds.length === 1
                      ? $t("storage.filesOne")
                      : $t("storage.filesMany", { count: message.attachmentIds.length })
                  }}
                </span>
              </Bubble>
              <p class="flex items-center gap-1 text-xs font-medium text-destructive">
                <CircleAlert class="size-3.5 shrink-0" aria-hidden="true" />
                {{ labelOf(message) }}
              </p>
              <p v-if="whyNotSent(message, room)" class="text-right text-xs text-muted-foreground">
                {{ $t(whyNotSent(message, room)!, { files: filesOf(message) }) }}
              </p>
              <div class="flex gap-1.5">
                <!-- Neither where nothing is left of it but a file that is gone. -->
                <Button
                  v-if="whyNotSent(message, room) !== 'room.why.onlyFileGone'"
                  variant="outline"
                  size="small"
                  @click="tryAgain(message.clientToken)"
                >
                  {{ $t("action.retry") }}
                </Button>
                <!-- Not where it may have arrived: that would be two messages. -->
                <Button
                  v-if="
                    message.state === 'refused' &&
                    canWrite &&
                    whyNotSent(message, room) !== 'room.why.onlyFileGone'
                  "
                  variant="outline"
                  size="small"
                  @click="takeBack(message)"
                >
                  {{ $t("action.edit") }}
                </Button>
                <Button variant="outline" size="small" @click="deleteNotSent(message.clientToken)">
                  {{ $t("action.delete") }}
                </Button>
              </div>
            </div>
          </MessageGroup>

          <!-- Messages written while the server could not be reached.
               Shown rather than hidden: somebody who typed something needs to
               see that it exists and has not gone yet. Marked as waiting
               rather than styled like the rest, because a message that looks
               sent and is not is the worse of the two mistakes. -->
          <MessageGroup v-if="waiting.length" :mine="true">
            <div class="flex flex-row-reverse items-center gap-2 px-0.5" data-on-ground>
              <Avatar :address="user?.address" :name="user?.address ?? ''" size="sm" />
              <span class="text-xs font-semibold">{{ $t("room.you") }}</span>
              <span class="flex items-center gap-1 text-[0.6875rem] text-muted-foreground">
                <CloudOff class="size-3" />
                {{ $t("room.waitingToSend") }}
              </span>
            </div>

            <!-- A queued message arrives rather than appearing: it came from
                 somewhere, and one that materialises in place reads as the
                 interface redrawing itself. -->
            <UiArrive tag="div" class="contents">
              <MessageRow
                v-for="(message, position) in waiting"
                :key="message.clientToken"
                :mine="true"
              >
                <!-- Withdrawing is offered while it is still ours to withdraw.
                   Once it reaches the server it is a sent message, and taking
                   it back is a deletion other people may already have seen. -->
                <div class="group/waiting flex items-center gap-1.5">
                  <Button
                    v-if="!message.state && canWrite"
                    variant="ghost"
                    class="size-7 shrink-0 p-0 opacity-0 transition-opacity group-hover/waiting:opacity-100 focus-visible:opacity-100 pointer-coarse:size-11 pointer-coarse:opacity-100"
                    :label="$ts('room.doNotSend', { body: inShort(message) })"
                    :aria-busy="takingBack.has(message.clientToken)"
                    @click="takeBack(message)"
                  >
                    <Spinner v-if="takingBack.has(message.clientToken)" class="size-3.5" />
                    <X v-else class="size-3.5" />
                  </Button>
                  <!-- With no message box to take it back to. -->
                  <Button
                    v-else-if="!message.state"
                    variant="outline"
                    size="small"
                    class="pointer-coarse:min-h-11"
                    @click="deleteNotSent(message.clientToken)"
                  >
                    {{ $t("action.delete") }}
                  </Button>

                  <div class="flex w-fit max-w-full flex-col items-end gap-1" data-on-ground>
                    <Bubble variant="mine" align="end" :continued="position > 0">
                      <MessageBody :body="message.body" />
                    </Bubble>
                  </div>
                </div>
              </MessageRow>
            </UiArrive>
          </MessageGroup>
        </div>
      </div>

      <div class="relative">
        <div
          v-if="!loading && !atLatest && (hasNewer || unseen > 0)"
          data-way-back
          class="pointer-events-none absolute inset-x-0 bottom-2 flex justify-center"
        >
          <Button
            variant="outline"
            class="pointer-events-auto rounded-full shadow-md"
            @click="
              timelineElement?.focus({ preventScroll: true });
              backToLatest();
            "
          >
            <ArrowDown class="size-3.5" aria-hidden="true" />
            {{ $t("room.backToLatest") }}
            <span v-if="unseen > 0" class="font-semibold">
              {{ $t("room.newWaiting", { count: unseen }) }}
            </span>
          </Button>
        </div>
      </div>
      <p class="sr-only" role="status">{{ arrivedAt }}</p>
      <p class="sr-only" role="status">
        {{ !loading && !atLatest && unseen > 0 ? $t("room.newWaiting", { count: unseen }) : "" }}
      </p>

      <footer class="shrink-0 px-4 pt-1 pb-4">
        <p class="flex h-4 items-center gap-1.5 text-xs text-muted-foreground" aria-live="polite">
          <Transition name="motion-fade">
            <span v-if="typingLabel" class="motion-typing" aria-hidden="true">
              <span /><span /><span />
            </span>
          </Transition>
          {{ typingLabel }}
        </p>

        <!-- What the reader has written here and not yet sent, so a message
             scheduled for tomorrow is not forgotten and written again. -->
        <Transition name="motion-fade">
          <button
            v-if="room?.member && waitingHere.length"
            type="button"
            class="mb-1.5 flex w-full cursor-pointer items-center gap-2 rounded-lg bg-muted/40 px-3 py-1.5 text-left text-xs text-muted-foreground transition-colors hover:bg-muted"
            data-scheduled-here
            @click="scheduledMessages.open(roomId)"
          >
            <CalendarClock class="size-3.5 shrink-0" aria-hidden="true" />
            <span class="truncate">
              {{
                waitingHere.length === 1
                  ? $t("scheduled.oneHere")
                  : $t("scheduled.manyHere", { count: waitingHere.length })
              }}
            </span>
            <span class="ml-auto shrink-0 font-medium text-foreground">{{
              $t("scheduled.view")
            }}</span>
          </button>
        </Transition>

        <LazyUnsentReplies
          v-if="keepsUnsent && !loading"
          :room-id="roomId"
          :draft-key="roomId"
          :usable="Boolean(room?.member && !room.archived)"
        />
        <MessageComposer
          v-if="room?.member"
          ref="composer"
          :room-id="roomId"
          :draft-key="roomId"
          :placeholder="
            room.archived
              ? $ts('room.archivedPlaceholder')
              : $ts('room.messagePlaceholder', { room: title })
          "
          :disabled="Boolean(room.archived)"
          :send="sendMessage"
          :edit-last="editLast"
          :direct-transfer="directTransferOffered"
          @error="error = $event"
        />

        <div
          v-else-if="room"
          class="flex items-center justify-between gap-4 rounded-xl border bg-surface px-3 py-2.5"
        >
          <p class="text-sm text-muted-foreground">{{ $t("room.joinToTakePart") }}</p>
          <Button @click="join">
            <Check class="size-3.5" />
            {{ $t("action.join") }}
          </Button>
        </div>
      </footer>

      <!-- Where a dragged file will go, so letting go is not a guess. -->
      <div
        v-if="isOverDropZone && room?.member && !room.archived"
        class="pointer-events-none absolute inset-2 z-40 grid place-items-center rounded-xl border-2 border-dashed border-primary bg-background/85 text-sm font-medium text-primary"
      >
        <span class="flex items-center gap-2">
          <Paperclip class="size-4" aria-hidden="true" />
          {{ $t("room.dropToAttach", { room: title }) }}
        </span>
      </div>
    </section>

    <CrashGuard away :reset="roomId" @failed="closeDialogs">
      <ContextMenu
        v-if="contextMenu.open.value"
        :items="contextMenu.items.value"
        :x="contextMenu.position.value.x"
        :y="contextMenu.position.value.y"
        @close="contextMenu.close"
      />

      <IssueFromMessage
        v-if="issueLinks.filing.value"
        :room-id="roomId"
        :message="issueLinks.filing.value"
        @close="issueLinks.filing.value = null"
        @filed="issueLinks.refresh()"
      />

      <DeleteMessageDialog
        v-if="pendingDelete"
        :text="plainText(pendingDelete.body)"
        :replies="threadSummaries[pendingDelete.id]?.replyCount ?? 0"
        :may-delete-replies="mayDeleteAny"
        @cancel="pendingDelete = null"
        @confirm="(withReplies) => remove(pendingDelete!.id, withReplies)"
      />

      <DeleteFileDialog
        v-if="fileDeletion.asking.value"
        v-bind="fileDeletion.asking.value"
        :room-id="roomId"
        :shared="room?.federated"
        @cancel="fileDeletion.asking.value = null"
        @done="fileDeletion.done"
      />

      <ConfirmDialog
        v-if="blocking"
        :title="$ts('room.blockThisPerson')"
        :detail="$ts('room.blockDetail', { name: nameAt(blocking.sender) })"
        :confirm-label="$ts('room.block')"
        @cancel="blocking = null"
        @confirm="blockSender(blocking.sender)"
      />

      <p
        v-if="blocked"
        class="fixed bottom-6 left-1/2 z-40 -translate-x-1/2 rounded-full bg-foreground px-4 py-2 text-xs font-medium text-background shadow-lg"
        role="status"
      >
        {{ $t("room.blockedNotTold") }}
      </p>

      <BanDialog
        v-if="banning"
        :name="nameAt(banning.sender)"
        @cancel="banning = null"
        @ban="(reason, hours) => banSender(banning!.sender, reason, hours)"
      />

      <Transition name="motion-toast">
        <p
          v-if="reported"
          class="fixed bottom-6 left-1/2 z-40 -translate-x-1/2 rounded-full bg-foreground px-4 py-2 text-xs font-medium text-background shadow-lg"
          role="status"
        >
          {{ $t("room.reportedToModerator") }}
        </p>
      </Transition>

      <ForwardDialog
        v-if="forwarding.length"
        :count="forwarding.length"
        :rooms="forwardableRooms"
        @cancel="forwarding = []"
        @forward="forwardTo"
      />

      <ReportDialog
        v-if="reporting"
        :body="plainText(reporting.body)"
        @cancel="reporting = null"
        @report="submitReport"
      />

      <LifetimeDialog
        v-if="expiring"
        :current="expiring.current"
        @cancel="expiring = null"
        @choose="(lifetime) => setLifetime(expiring!.id, lifetime)"
      />

      <LazyChannelInvitations
        v-if="showingCode && room"
        :room="room"
        @close="
          showingCode = false;
          returnFocus(menuButton);
        "
      />
    </CrashGuard>

    <!-- The thread is here already: what may not come is a small part of it. -->
    <CrashGuard
      :fetched="!openThreadId"
      :reset="`${roomId} ${openThreadId} ${filesOpen}`"
      class="border-l bg-surface-sunken max-md:fixed max-md:inset-0 max-md:z-30 md:w-96 md:flex-none"
      @close="openThreadId ? (openThreadId = null) : closeFiles()"
    >
      <!-- One after the other, so that a change of panel is never two wide. -->
      <Transition name="motion-panel" mode="out-in">
        <ThreadPanel
          v-if="openThreadId && user"
          ref="threadPanel"
          :room-id="roomId"
          :root-id="openThreadId"
          :room="room"
          :highlight="threadHighlight"
          @close="openThreadId = null"
          @replied="refreshThreadCounts"
          @read="countRepliesSoon"
        />
        <LazyFilesPanel
          v-else-if="filesOpen"
          ref="filesPanel"
          :room-id="roomId"
          :shared="room?.federated"
          @close="closeFiles"
          @go="goToFile"
          @reply="openThread"
        />
      </Transition>
    </CrashGuard>
  </div>
</template>

<style scoped>
@reference "#layers/ui/app/assets/css/main.css";

/*
 * Marks the message a search or a thread jumped to.
 *
 * :deep, because the class is set on a child component's root element rather
 * than on markup this file owns. It runs once and leaves nothing behind: it
 * says how the reader got here, not something about the message.
 */
:deep(.just-found) {
  animation: found 2s ease-out;
  border-radius: var(--radius-lg);
}

@keyframes found {
  0%,
  40% {
    background-color: color-mix(in oklab, var(--color-primary) 22%, transparent);
  }
  100% {
    background-color: transparent;
  }
}

/* Somebody who turned motion down still sees which message it is: the mark is
   shown without fading, by a rule in the motion stylesheet keyed off the
   preference. */
</style>
