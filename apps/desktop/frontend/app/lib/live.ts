import type {
  LiveSocketFactory,
  LiveSocketHandlers,
} from "#layers/ui/app/composables/useLiveSocket";

/** The connection as Go holds it, of which there is one. */
export interface Bridge {
  connect(): Promise<void>;
  send(message: Record<string, unknown>): Promise<void>;
  close(): Promise<void>;
}

/**
 * Shares Go's one connection between all who ask for one, which a browser gives
 * a socket each: the conversation, calls, files on their way.
 *
 * The first connects, whoever comes later is told that it is open, and the last
 * to go closes it. What a conversation subscribed to stays so after it was left,
 * for as long as the same person is here: what is written there is still to be
 * notified of.
 */
export function shareLive(bridge: Bridge, who: () => string) {
  /** All who use it, each with the conversations it subscribed to. */
  const owners = new Map<LiveSocketHandlers, Set<string>>();
  let open = false;
  /** Counts the connections, as an earlier one may answer late. */
  let latest = 0;
  /** The closing of the one before, which must not reach Go after the next. */
  let closing = Promise.resolve();
  let rooms = new Set<string>();
  let whose = "";
  /** Who said last which conversation is on screen, if one is. */
  let viewer: LiveSocketHandlers | undefined;

  const say = (message: Record<string, unknown>) =>
    // Sent before the connection was open, or after it closed. Everybody says
    // again what they are watching on the next open, so nothing is lost.
    void bridge.send(message).catch(() => {});
  const close = () => (closing = bridge.close().catch(() => {}));

  function connect() {
    const mine = ++latest;
    if (whose !== who()) rooms = new Set();
    whose = who();
    closing
      .then(() => bridge.connect())
      .then(
        // Everybody may have gone while it was being opened.
        () => void (owners.size || close()),
        // Not reached, which is the same as one that was open and dropped.
        () => mine === latest && closed(),
      );
  }

  function closed() {
    open = false;
    const told = [...owners.keys()];
    owners.clear();
    for (const { onClose } of told) onClose();
  }

  const openSocket: LiveSocketFactory = (handlers) => {
    const mine = new Set<string>();
    owners.set(handlers, mine);
    if (owners.size === 1) connect();
    // Once it has what this returns, which it sends with.
    else if (open) queueMicrotask(() => open && owners.has(handlers) && handlers.onOpen());

    return {
      send(message) {
        const named = message.rooms as string[] | undefined;
        if (message.action === "viewing") viewer = message.room ? handlers : undefined;
        else if (message.action === "subscribe") {
          for (const room of named!) {
            rooms.add(room);
            mine.add(room);
          }
        } else if (message.action === "unsubscribe") {
          for (const room of named!) mine.delete(room);
          const nobodys = named!.filter((room) => ![...owners.values()].some((o) => o.has(room)));
          for (const room of nobodys) rooms.delete(room);
          if (!nobodys.length) return;
          message = { ...message, rooms: nobodys };
        }
        say(message);
      },
      close() {
        if (!owners.delete(handlers)) return;
        if (owners.size) {
          // It is on screen no longer, and what is new there is to be told of.
          if (viewer === handlers) say({ action: "viewing", room: "" });
          return;
        }
        open = false;
        latest++;
        close();
      },
    };
  };

  return {
    openSocket,
    opened() {
      if (!owners.size) return;
      open = true;
      // What was left and is still listened to. The others ask for theirs.
      if (rooms.size) say({ action: "subscribe", rooms: [...rooms] });
      for (const { onOpen } of [...owners.keys()]) onOpen();
    },
    frame(data: string) {
      for (const { onMessage } of [...owners.keys()]) onMessage(data);
    },
    closed,
  };
}
