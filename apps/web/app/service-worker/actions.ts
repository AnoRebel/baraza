import {
  endedAs,
  hasLeft,
  keep,
  type KeptReply,
  lettingGo,
  whileSending,
  type Words,
} from "../lib/keptReplies";

/*
 * What can be done from a notification. Apart from the worker so that it can be
 * tried without one.
 */

/** What the server sends. */
export interface PushPayload {
  title?: string;
  body?: string;
  room?: string;
  event?: string;
  /** The first message of the thread it is in, if it is in one. */
  thread?: string;
  /** Whether it can be answered: only where its words are shown. */
  reply?: boolean;
  /** Another server hosts the conversation, and would post a repeated answer twice. */
  hostedElsewhere?: boolean;
  /** Set when somebody is calling. */
  call?: string;
  /** The account it is for. */
  person?: string;
}

/** What a notification remembers of what it is about. */
export interface NotificationData {
  person?: string;
  room?: string;
  event?: string;
  thread?: string;
  hostedElsewhere?: boolean;
  /** When it was shown. */
  at?: number;
  /** It is about a reply that was not sent. */
  unsent?: boolean;
  /** That reply, where the device had no room to keep it. */
  words?: string;
}

/**
 * A button, or a box to type in. The box is not in the standard: a browser that
 * has none shows a button, and pressing that brings no words.
 */
export interface OfferedAction {
  action: "reply" | "read" | "decline";
  title: string;
  type?: "text";
  placeholder?: string;
}

export function actionsFor(payload: PushPayload, words: Words): OfferedAction[] {
  if (!payload.room || !payload.person) return [];
  if (payload.call) return [{ action: "decline", title: words.decline }];
  if (!payload.reply || !payload.event) return [];
  return [
    { action: "reply", type: "text", title: words.reply, placeholder: words.writeReply },
    { action: "read", title: words.markRead },
  ];
}

/** Where pressing a notification leads, with the keyboard in the message box or not. */
export function conversationAt({ room, event, thread }: NotificationData, write: boolean): string {
  if (!room) return "/";
  const query = new URLSearchParams();
  if (event) query.set("at", event);
  if (thread) query.set("thread", thread);
  if (write) query.set("write", "1");
  // So that going to the same place twice is going there twice.
  if (query.size) query.set("jump", String(Date.now()));
  return `/rooms/${encodeURIComponent(room)}${query.size ? `?${query}` : ""}`;
}

/** Long enough for a slow connection, and short of what browsers give a worker. */
const patience = 20_000;

/** Asks the server. Nothing, when what came back is no answer of its own. */
async function ask(path: string, body?: object) {
  try {
    const response = await fetch(path, {
      signal: AbortSignal.timeout(patience),
      ...(path !== "/api/me" && { method: "POST" }),
      ...(body && {
        body: JSON.stringify(body),
        headers: { "Content-Type": "application/json" },
      }),
    });
    const said = (await response.json().catch(() => null)) as { id?: unknown } | null;
    return { status: response.status, id: said?.id };
  } catch {
    return undefined;
  }
}

/** Whether the person a notification was for is the one signed in here. */
async function isHere(person: string | undefined): Promise<"here" | "signedOut" | "unreachable"> {
  for (let attempt = 0; attempt < 2; attempt++) {
    const me = await ask("/api/me");
    if (me?.status === 200 && typeof me.id === "string") {
      return me.id === person ? "here" : "signedOut";
    }
    if (me?.status === 401 || me?.status === 403) return "signedOut";
  }
  return "unreachable";
}

const about = ({ room, event }: NotificationData) =>
  `/api/rooms/${encodeURIComponent(room!)}/messages/${encodeURIComponent(event!)}`;

/** What the server says when somebody else is signed in than a request is from. */
const notThem = 412;

type Ending = "sent" | "failed" | "signedOut" | "unsure" | "unsureSignedOut";

/** Sends it, twice where the server knows the second for the first. */
async function send(to: NotificationData, body: string, clientToken: string): Promise<Ending> {
  const who = await isHere(to.person);
  if (who !== "here") return who === "signedOut" ? "signedOut" : "failed";

  for (let attempt = 0; attempt < (to.hostedElsewhere ? 1 : 2); attempt++) {
    const answer = await ask(`${about(to)}/answer`, { body, clientToken, from: to.person });
    if (answer?.status === 201 && typeof answer.id === "string") return "sent";
    // Its server says 409 as well where the hosting one took too long, which
    // may have it all the same.
    const refused =
      answer &&
      answer.status >= 400 &&
      answer.status < 500 &&
      !(answer.status === 409 && to.hostedElsewhere);
    const gone = answer?.status === 401 || answer?.status === notThem;
    if (refused && !attempt) return gone ? "signedOut" : "failed";
    // The first try may have arrived, while they were still here.
    if (gone) return "unsureSignedOut";
  }
  // Something was lost on the way, and it may have been only the answer.
  return "unsure";
}

/** What to tell somebody whose reply was not sent. */
export interface NotSent {
  title: "replyNotSent" | "replyMaybeNotSent";
  detail: "openToTryAgain" | "checkConversation" | "signedOut";
  /** The reply itself, where it could not be kept anywhere else. */
  words?: string;
}

/**
 * Sends what was typed, as the person the notification was for and nobody else.
 * It is kept on the device first, and until the server is known to have it.
 */
export function answer(
  to: NotificationData,
  text: string,
  sending = () => {},
): Promise<NotSent | undefined> {
  const reply: KeptReply = {
    token: crypto.randomUUID(),
    person: to.person!,
    room: to.room!,
    thread: to.thread,
    text,
    state: "sending",
    at: Date.now(),
  };
  return whileSending(reply.token, async () => {
    const kept = await keep(reply);
    if (kept === "signedOut") return { title: "replyNotSent", detail: "signedOut" };
    sending();

    const ending = await send(to, text, reply.token);
    if (ending === "sent") {
      if (kept === "kept") await lettingGo([reply.token]);
      return undefined;
    }
    const unsure = ending === "unsure" || ending === "unsureSignedOut";
    // Not if they signed out meanwhile, which leaves nothing to show.
    const stillTheirs =
      kept === "full"
        ? !(await hasLeft(reply.person))
        : await endedAs(reply.token, unsure ? "unsure" : "failed");
    return {
      title: unsure ? "replyMaybeNotSent" : "replyNotSent",
      detail:
        !stillTheirs || ending === "signedOut" || ending === "unsureSignedOut"
          ? "signedOut"
          : unsure
            ? "checkConversation"
            : "openToTryAgain",
      ...(kept === "full" && stillTheirs && { words: text }),
    };
  });
}

/** Marks the message as read, or declines the call. Says whether it was done. */
export async function act(to: NotificationData, action: "read" | "decline"): Promise<boolean> {
  if ((await isHere(to.person)) !== "here") return false;
  const done = await ask(
    action === "read"
      ? `${about(to)}/seen`
      : `/api/rooms/${encodeURIComponent(to.room!)}/call/decline`,
    { from: to.person },
  );
  return done !== undefined && done.status < 300;
}
