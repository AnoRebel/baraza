import type { UnsentReply } from "#layers/ui/app/composables/useUnsentReplies";

/*
 * What the service worker and the page both know about notifications: the words
 * on them, and the replies typed in one that are not known to have arrived.
 *
 * In the Cache API, which both can reach. Each reply is an entry of its own,
 * so that two of them never overwrite each other.
 */

/** What notifications say, in the language of whoever is here. */
const inEnglish = {
  reply: "Reply",
  writeReply: "Write a reply",
  markRead: "Mark as read",
  decline: "Decline",
  replyNotSent: "Your reply wasn't sent",
  openToTryAgain: "Open the conversation to try again",
  replyMaybeNotSent: "Your reply may not have been sent",
  checkConversation: "Check the conversation",
  signedOut: "You are signed out",
};
export type Words = typeof inEnglish;

/** A reply, kept from before it is sent until the server or a message box has it. */
export interface KeptReply extends UnsentReply {
  /** Whose it is, by the account and not by the name, which can change. */
  person: string;
  room: string;
  thread?: string;
  state: "sending" | "failed" | "unsure";
  /** When it was typed. */
  at: number;
}

/** What the page tells the worker. */
export type ToWorker =
  | { type: "SIGNED_IN"; person: string; words?: Partial<Words> }
  | { type: "SIGNED_OUT"; person: string }
  | { type: "CONVERSATION_OPENED"; room: string; thread?: string };

/** And the worker the page: to go somewhere, where it is, or that a reply is on its way. */
export type ToPage = { type: "OPEN"; path: string } | { type: "WHERE" } | { type: "REPLYING" };

const replies = "baraza-replies";
const notifications = "baraza-notifications";
const wordsAt = "/notifications/words";
const replyAt = (token: string) => `/kept-reply/${token}`;
const signedOutAt = (person: string) => `/signed-out/${person}`;

async function read<T>(name: string, at: string): Promise<T | undefined> {
  // Asked first, since opening one that is not there would make it.
  if (!(await caches.has(name))) return undefined;
  return (await (await caches.open(name)).match(at))?.json();
}
const write = async (name: string, at: string, value: unknown) =>
  (await caches.open(name)).put(at, Response.json(value));

/** Runs with nothing else moving kept replies about, in any tab or the worker. */
export const alone = <T>(work: () => Promise<T>): Promise<T> =>
  navigator.locks.request(replies, work) as Promise<T>;

/*
 * Held for as long as a reply is being sent. The browser lets go of it when it
 * stops the worker, which is how an interrupted one is told from one still on
 * its way.
 */
const sendingLock = (token: string) => `baraza-reply:${token}`;
export const whileSending = <T>(token: string, work: () => Promise<T>): Promise<T> =>
  navigator.locks.request(sendingLock(token), work) as Promise<T>;

export const words = async (): Promise<Words> => ({
  ...inEnglish,
  ...(await read<Partial<Words>>(notifications, wordsAt).catch(() => undefined)),
});

/** Who signed out, also where the device has no room to write that down. */
const left = new Set<string>();
export const hasLeft = async (person: string) =>
  left.has(person) || Boolean(await read(notifications, signedOutAt(person)));

export async function signedIn(person: string, said?: Partial<Words>): Promise<void> {
  left.delete(person);
  if (said) await write(notifications, wordsAt, said).catch(() => {});
  await (await caches.open(notifications)).delete(signedOutAt(person));
}

/** Somebody signed out, which leaves nothing of theirs behind. */
export function signedOut(person: string): Promise<void> {
  left.add(person);
  return alone(async () => {
    const theirs = (await all()).filter((reply) => reply.person === person);
    await lettingGo(theirs.map(({ token }) => token));
    await write(notifications, signedOutAt(person), true).catch(() => {});
  });
}

async function all(): Promise<KeptReply[]> {
  if (!(await caches.has(replies))) return [];
  const cache = await caches.open(replies);
  const found = await Promise.all(
    (await cache.keys()).map(
      async (at) => (await cache.match(at))?.json() as Promise<KeptReply | undefined>,
    ),
  );
  return found.filter((reply) => reply !== undefined).sort((one, other) => one.at - other.at);
}

/** Keeps a reply, unless its writer signed out or the device has no room. */
export const keep = (reply: KeptReply): Promise<"kept" | "signedOut" | "full"> =>
  alone(async () => {
    if (await hasLeft(reply.person)) return "signedOut";
    try {
      await write(replies, replyAt(reply.token), reply);
      return "kept";
    } catch {
      return "full";
    }
  });

/** Says how sending ended. False when it is not kept any more: they signed out. */
export const endedAs = (token: string, state: KeptReply["state"]): Promise<boolean> =>
  alone(async () => {
    const reply = await read<KeptReply>(replies, replyAt(token));
    if (!reply) return false;
    // Without room to say so, it is found to have been cut short later on.
    await write(replies, replyAt(token), { ...reply, state }).catch(() => {});
    return true;
  });

export async function lettingGo(tokens: string[]): Promise<void> {
  const cache = await caches.open(replies);
  await Promise.all(tokens.map((token) => cache.delete(replyAt(token))));
}

/** A reply as it stands, or nothing while it is being sent, or once it was. */
async function settled(reply: KeptReply): Promise<KeptReply | undefined> {
  if (reply.state !== "sending") return reply;
  return navigator.locks.request(sendingLock(reply.token), { ifAvailable: true }, async (free) => {
    if (!free) return undefined;
    // Read again, as it may have ended a moment ago.
    const now = await read<KeptReply>(replies, replyAt(reply.token));
    return now?.state === "sending" ? { ...now, state: "unsure" as const } : now;
  });
}

/**
 * One person's replies in a conversation or one of its threads, oldest first.
 * One being sent is left out, and `again` is called when that has ended.
 */
export async function waitingFor(
  person: string,
  room: string,
  thread: string | undefined,
  again: () => void,
): Promise<KeptReply[]> {
  const waiting: KeptReply[] = [];
  for (const reply of await all()) {
    if (reply.person !== person || reply.room !== room || reply.thread !== thread) continue;
    const now = await settled(reply);
    if (now) waiting.push(now);
    else void navigator.locks.request(sendingLock(reply.token), () => {}).then(again);
  }
  return waiting;
}

/** One person's that the worker was stopped in the middle of, once each. They may have arrived. */
export const cutShort = (person: string | undefined): Promise<KeptReply[]> =>
  alone(async () => {
    const found: KeptReply[] = [];
    const theirs = (await all()).filter((reply) => reply.person === person);
    for (const reply of theirs.filter(({ state }) => state === "sending")) {
      const now = await settled(reply);
      if (now?.state !== "unsure") continue;
      await write(replies, replyAt(now.token), now);
      found.push(now);
    }
    return found;
  });
