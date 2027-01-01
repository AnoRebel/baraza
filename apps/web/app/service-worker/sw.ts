/// <reference lib="webworker" />

import { CacheableResponsePlugin } from "workbox-cacheable-response";
import type { WorkboxPlugin } from "workbox-core/types.js";
import { ExpirationPlugin } from "workbox-expiration";
import {
  cleanupOutdatedCaches,
  createHandlerBoundToURL,
  precacheAndRoute,
} from "workbox-precaching";
import { NavigationRoute, registerRoute } from "workbox-routing";
import { CacheFirst } from "workbox-strategies";

import {
  attachmentAt,
  attachmentCache,
  chatPictures,
  dropAttachment,
  forgetAttachment,
  forgetAttachments,
  formerAttachmentCaches,
} from "../lib/attachmentCache";
import {
  cutShort,
  signedIn,
  signedOut,
  type ToPage,
  type ToWorker,
  words as wordsNow,
} from "../lib/keptReplies";
import {
  act,
  actionsFor,
  answer,
  conversationAt,
  type NotificationData,
  type NotSent,
  type OfferedAction,
  type PushPayload,
} from "./actions";

/*
 * The service worker.
 *
 * Written out rather than generated, because a generated one cannot be given a
 * push handler — and receiving a notification while the application is closed
 * is the whole reason a phone installs this. Everything the generated worker
 * did is still here; what is added is the part below the caching.
 *
 * This file runs in a worker with no DOM and no application: it cannot read a
 * store, call a composable, or ask the user anything. What it knows is what
 * the push payload tells it.
 */

declare const self: ServiceWorkerGlobalScope & {
  __WB_MANIFEST: Array<{ url: string; revision: string | null }>;
};

/*
 * The built assets, injected here at build time.
 *
 * Their names carry content hashes, so a file that is present is the right
 * one and stale entries can be dropped outright.
 *
 * The words of the interface are among them, at an address that stays the
 * same: the application asks for them with ?v= and which words it was built
 * with. That is ignored here, because the ones kept are always those of the
 * version this worker opens.
 */
precacheAndRoute(self.__WB_MANIFEST, {
  // The first two are what is ignored when nothing is said.
  ignoreURLParametersMatching: [/^utm_/, /^fbclid$/, /^v$/],
});
cleanupOutdatedCaches();

// Attachments kept under names nothing reads now.
self.addEventListener("activate", (event) => {
  event.waitUntil(Promise.all(formerAttachmentCaches.map((name) => caches.delete(name))));
});

/*
 * What must never be answered from the cache.
 *
 * A single-page application answers any navigation with its shell, which is
 * what makes a deep link work offline. Unqualified, that swallows the API and
 * the live connection with it: a socket upgrade answered with a cached
 * document does not fail in a way anything reports — it simply never connects,
 * and the application looks merely quiet.
 *
 * Baraza serves its live connection at /api/live rather than a path of its own,
 * so one rule covers both.
 */
const denylist = [
  /^\/api\//,
  // Anything with an extension, which a browser fetches rather than navigates
  // to. A download answered with the shell is a corrupt file rather than an
  // error, and a corrupt file is harder to diagnose. Not a person's page,
  // whose username may have a dot in it.
  /^\/(?!u\/).*\.[a-z0-9]+$/i,
];

registerRoute(new NavigationRoute(createHandlerBoundToURL("/"), { denylist }));

/*
 * The address an attachment is kept under.
 *
 * Without its query string, which is not part of what identifies one: a
 * cache-buster, a tracking parameter, a resize hint a future version adds
 * would otherwise store the file under a key nothing asks for again — an entry
 * that fills the cache and is never served, so the attachment is missing
 * offline while appearing to be kept.
 *
 * Except whether a preview was asked for revealed, or as a cover. A sensitive
 * photo has both, and that alone says which this is.
 */
function keptAs(address: string): string {
  const url = new URL(address);
  const asked = isPreview(url)
    ? ["reveal", "cover"].find((name) => url.searchParams.get(name))
    : undefined;
  url.search = asked ? `?${asked}=1` : "";
  return url.href;
}

const isPreview = (url: URL) => url.pathname.endsWith("/preview");

/*
 * Whether a preview is what its address says, and so may be kept there.
 *
 * Somebody who has not heard that a photo was marked asks for it plainly and
 * is given its cover, which must not outlive the mark; one who has not heard
 * that the mark was lifted asks for the cover and is given the photo. The
 * server says of a cover that it is one, which is how the two are told apart.
 */
function isAsAddressed(address: string, response: Response): boolean {
  const url = new URL(address);
  if (!isPreview(url)) return true;
  const isCover = response.headers.has("X-Baraza-Cover");
  return isCover === new URL(keptAs(address)).searchParams.has("cover");
}

/*
 * How many times the person files were being kept for has gone.
 *
 * A file asked for before that and answered after it would otherwise be kept
 * for whoever comes next. A worker that is stopped forgets the count, but one
 * with an answer still to come is not stopped.
 */
let departures = 0;

/** Attachments that were deleted, for the same reason. */
const deleted = new Set<string>();
const isDeleted = (address: string) => deleted.has(attachmentAt(address) ?? "");

const onlyWhileTheyAreHere: WorkboxPlugin = {
  handlerWillStart: async ({ state }) => {
    if (state) state.departures = departures;
  },
  cacheWillUpdate: async ({ request, response, state }) =>
    state?.departures === departures &&
    !isDeleted(request.url) &&
    isAsAddressed(request.url, response)
      ? response
      : null,
  // They, or it, may have gone while it was being written.
  cacheDidUpdate: async ({ cacheName, request, state }) => {
    if (state?.departures !== departures) await caches.delete(cacheName);
    else if (isDeleted(request.url)) await dropAttachment(attachmentAt(request.url)!);
  },
};

/*
 * Attachments, kept once they have been fetched.
 *
 * Cache first rather than network first, and deliberately: an attachment is
 * addressed by an identifier that never names different bytes, so a cached
 * copy is not a stale copy — it is the same file. Revalidating one would spend
 * a request to be told what is already known.
 *
 * This is the difference between scrolling back through a conversation on a
 * bus and seeing a column of broken images.
 */
registerRoute(
  /*
   * Matched on the path alone.
   *
   * An earlier version also required request.destination to be "image" or
   * "video", which quietly excluded most of the ways an attachment is
   * actually fetched: a plain fetch has no destination, and neither does a
   * prefetch. The path already says what this is, and the endpoint serves
   * nothing else.
   *
   * With the picture behind somebody's own chats, which is as private and has
   * a new address whenever it is another picture.
   */
  ({ url }) =>
    url.pathname.startsWith("/api/attachments/") || url.pathname.startsWith(chatPictures),
  new CacheFirst({
    cacheName: attachmentCache,
    /*
     * A Vary header would otherwise make a stored response unmatchable: the
     * browser compares the named request headers, and one that differs by an
     * Accept the browser chose this time is a miss against a file that is
     * sitting right there.
     */
    matchOptions: { ignoreVary: true },
    plugins: [
      { cacheKeyWillBeUsed: async ({ request }) => keptAs(request.url) },
      onlyWhileTheyAreHere,
      /*
       * Only successful responses.
       *
       * Without this an authentication failure or a 404 is cached as though it
       * were the file, and the image stays broken after the problem that broke
       * it is fixed — including across a reconnection.
       */
      new CacheableResponsePlugin({ statuses: [200] }),
      new ExpirationPlugin({
        /*
         * Bounded, because a phone's storage is not. Both limits matter: a
         * hundred large images would be more than somebody bargained for, and
         * a month-old attachment is one nobody is scrolling back to.
         */
        maxEntries: 200,
        maxAgeSeconds: 30 * 24 * 60 * 60,
        // Frees the space rather than leaving it held by a cache the browser
        // has already decided to evict from.
        purgeOnQuotaError: true,
      }),
    ],
  }),
);

/*
 * A new version, applied when the application asks rather than at once.
 *
 * Reloading under somebody who is typing loses what they were writing. The
 * application prompts, and only then does the waiting worker take over.
 */
self.addEventListener("message", (event) => {
  if (event.data?.type === "SKIP_WAITING") void self.skipWaiting();
  if (event.data?.type === forgetAttachments) {
    departures += 1;
    event.waitUntil(caches.delete(attachmentCache));
  }
  if (event.data?.type === forgetAttachment) {
    deleted.add(event.data.id);
    event.waitUntil(dropAttachment(event.data.id));
  }
});

/*
 * What a page says that notifications depend on: who is here and the words of
 * their language, that they signed out, and what they have opened.
 */
self.addEventListener("message", (event) => {
  const told = event.data as ToWorker | undefined;
  if (told?.type === "SIGNED_IN") {
    event.waitUntil(signedIn(told.person, told.words).then(() => sayWhatWasCutShort(told.person)));
  }
  if (told?.type === "SIGNED_OUT") {
    const { person } = told;
    event.waitUntil(Promise.all([signedOut(person), takeDown((data) => data.person === person)]));
  }
  if (told?.type === "CONVERSATION_OPENED") {
    event.waitUntil(
      takeDown((data) => isIn(data, told) && Boolean(data.event || data.unsent) && !data.words),
    );
  }
});

/** Whether one is about a conversation, or about the same thread of it. */
const isIn = (data: NotificationData, where: { room?: string; thread?: string }) =>
  data.room === where.room && data.thread === where.thread;

/** Closes the notifications that are showing and that this is true of. */
async function takeDown(which: (data: NotificationData) => boolean) {
  for (const shown of await self.registration.getNotifications()) {
    if (which((shown.data as NotificationData | null) ?? {})) shown.close();
  }
}

/*
 * What a push carried, or nothing.
 *
 * A payload that is absent, empty, or not the JSON this server sends all reach
 * the same place: a notification saying something happened. Anything else
 * would mean a thrown error inside a push handler, and a handler that throws
 * shows no notification at all.
 */
function readPayload(event: PushEvent): PushPayload {
  try {
    return (event.data?.json() as PushPayload | undefined) ?? {};
  } catch {
    return {};
  }
}

/*
 * A notification arriving while the application is closed.
 *
 * The payload has already been decided by the server, including whether it may
 * carry message content — somebody who asked for content to be hidden has that
 * honoured before it is encrypted, not here. This worker displays what it is
 * given and adds nothing.
 */
self.addEventListener("push", (event) => {
  /*
   * A push with no readable payload still shows something.
   *
   * Browsers require that a push permission is not used silently, and some
   * services deliver an empty push to keep a subscription alive. Showing
   * nothing risks the browser revoking the permission; showing a bare notice
   * is honest about what is known.
   */
  const payload = readPayload(event);

  const title = payload.title || "Baraza";
  const body = payload.body || "Something happened";

  if (payload.call) {
    event.waitUntil(ringing(payload, title, body));
    return;
  }

  event.waitUntil(arrived(payload, title, body).then(() => sayWhatWasCutShort(payload.person)));
});

async function arrived(payload: PushPayload, title: string, body: string) {
  const words = await wordsNow();
  await show(title, {
    body,
    /*
     * Grouped by conversation, so ten messages in one channel replace each
     * other rather than filling a lock screen. Without a tag, a busy
     * conversation buries everything else a phone was showing.
     *
     * But not one that can be answered: somebody may be typing in it when
     * the next message comes, and would lose what they had written. The
     * server gathers a burst into one push, and those of a conversation go
     * together once it is opened.
     */
    tag: payload.reply
      ? `message:${payload.event}`
      : payload.room
        ? `room:${payload.room}`
        : "baraza",
    actions: actionsFor(payload, words),
    data: dataOf(payload),
  });
}

/** What a notification needs to be acted on once it is pressed. */
const dataOf = ({ person, room, event, thread, hostedElsewhere }: PushPayload) =>
  ({ person, room, event, thread, hostedElsewhere, at: Date.now() }) satisfies NotificationData;

/** Shows a notification with this application's picture. */
const show = (title: string, options: NotificationOptions & { actions?: OfferedAction[] }) =>
  self.registration.showNotification(title, {
    icon: "/icon-192.png",
    badge: "/icon-192.png",
    ...options,
  });

/*
 * Somebody calling.
 *
 * A window already showing the application rings by itself, from its live
 * connection, so nothing is shown then; browsers allow a silent push while one
 * of the site's windows is visible. Otherwise the notification stays until it
 * is acted on, and the application closes it when the ring ends.
 */
async function ringing(payload: PushPayload, title: string, body: string) {
  const windows = await self.clients.matchAll({ type: "window", includeUncontrolled: true });
  if (windows.some((each) => each.visibilityState === "visible")) return;
  await show(title, {
    body,
    tag: `call:${payload.call}`,
    requireInteraction: true,
    actions: actionsFor(payload, await wordsNow()),
    data: dataOf(payload),
  });
}

/*
 * Says that a reply was not sent, and leads to its conversation, where the
 * words are put in the message box. They are in the notification only where the
 * device had no room for them.
 */
async function sayNotSent({ person, room, thread }: NotificationData, said: NotSent) {
  const words = await wordsNow();
  await show(words[said.title], {
    body: [words[said.detail], said.words].filter(Boolean).join("\n"),
    // One that holds the only copy is not replaced by the next.
    tag: `unsent:${room}:${thread ?? ""}:${said.words ? Date.now() : ""}`,
    data: { person, room, thread, unsent: true, words: said.words } satisfies NotificationData,
  });
}

/** And of somebody's that the browser stopped this worker in the middle of sending. */
async function sayWhatWasCutShort(person: string | undefined) {
  for (const reply of await cutShort(person)) {
    await sayNotSent(reply, { title: "replyMaybeNotSent", detail: "checkConversation" });
  }
}

/*
 * A notification pressed, one of its buttons, or a reply typed in it.
 *
 * A browser that has no box to type in brings no words with Reply, and an empty
 * reply has none either: both open the conversation, ready to write.
 */
self.addEventListener("notificationclick", (event) => {
  const { action, notification } = event;
  const reply = (event as NotificationEvent & { reply?: string | null }).reply?.trim();
  const data = (notification.data as NotificationData | null) ?? {};
  // Unless it holds the only copy of a reply, to be read and copied from.
  if (!data.words) notification.close();

  event.waitUntil(
    action === "reply" && reply
      ? replied(data, reply)
      : action === "read" || action === "decline"
        ? act(data, action).then((done) => (done && action === "read" ? readUpTo(data) : undefined))
        : open(data, action === "reply" || Boolean(data.unsent)),
  );
});

async function replied(data: NotificationData, text: string) {
  const notSent = await answer(data, text, () => {
    // A page that has the conversation open is to give the words back if it
    // comes to that, so it is told to look out for them.
    void self.clients
      .matchAll({ type: "window", includeUncontrolled: true })
      .then((pages) => pages.forEach((page) => page.postMessage({ type: "REPLYING" } as ToPage)));
  });
  if (notSent) await sayNotSent(data, notSent);
  else await readUpTo(data);
}

/** Closes what was read with a message: that conversation's until then. */
const readUpTo = (read: NotificationData) =>
  takeDown((data) => isIn(data, read) && Boolean(data.event) && (data.at ?? 0) <= (read.at ?? 0));

/*
 * Goes to what a notification is about, in a window that is open if there is
 * one: somebody with the application on another channel wants that window taken
 * there, not a second one. One that shows the conversation already comes first.
 */
async function open(data: NotificationData, write: boolean) {
  const path = conversationAt(data, write);
  const here = new URL(path, self.location.origin).pathname;
  const at = (page: WindowClient) => new URL(page.url).pathname;
  const pages = (await self.clients.matchAll({ type: "window", includeUncontrolled: true }))
    // A guest's window, in a call and nowhere else.
    .filter((page) => !at(page).startsWith("/call/"));
  // Asked, since what the browser says is only where each was loaded.
  const shows =
    pages.length > 1
      ? await Promise.all(pages.map((page) => ask(page, { type: "WHERE" }, 300)))
      : [];
  const page = pages[shows.indexOf(here)] ?? pages[0];
  if (!page) return void (await self.clients.openWindow(path));

  // Asked to go there by itself, as loading it anew would end a call and lose
  // the files somebody has picked: that is only for one with no answer. And
  // before it comes to the front, where it would otherwise take what it
  // shows now for what was opened.
  const going = ask(page, { type: "OPEN", path }, 2000);
  await page.focus().catch(() => {});
  if (await going) return;
  // One this worker does not control cannot be taken anywhere.
  await page.navigate(path).catch(() => self.clients.openWindow(path));
}

/** What a page answers, or nothing if it does not within so many milliseconds. */
function ask(page: WindowClient, message: ToPage, patience: number): Promise<unknown> {
  return new Promise((resolve) => {
    const { port1, port2 } = new MessageChannel();
    port1.onmessage = ({ data }) => resolve(data);
    setTimeout(resolve, patience);
    page.postMessage(message, [port2]);
  });
}
