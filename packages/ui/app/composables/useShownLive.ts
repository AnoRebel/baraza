import type { Message } from "@baraza/types";
import { isOwnAddress } from "#layers/ui/app/lib/names";

/** How many messages the server takes with one read mark. */
const mostAtOnce = 500;

/**
 * Which messages the reader was shown as they arrived.
 *
 * The server knows what was on a page somebody asked for. One that came by the
 * live connection was on none, and a message that disappears a while after it is
 * seen waits to be told, so its id goes with the read mark.
 */
export function useShownLive() {
  const { user } = useAuth();
  /** What has arrived and the server has not been told of, shown yet or not. */
  const untold = new Set<string>();

  function arrived(event: Message) {
    if (event.type === "message.sent" && !isOwnAddress(user.value, event.sender)) {
      untold.add(event.id);
    }
  }

  /**
   * Sends a read mark with those of the messages in a list, if it is in front of
   * the reader, which is asked only when there are some. Nothing is sent for a
   * mark that has not moved when there are none. Answers whether it was; when
   * it fails they go with the next one.
   */
  async function report(
    list: Message[],
    inView: () => boolean,
    moved: boolean,
    mark: (ids: string[]) => Promise<void>,
  ): Promise<boolean> {
    let ids = list.map((event) => event.id).filter((id) => untold.has(id));
    if (ids.length && !inView()) ids = [];
    if (!moved && !ids.length) return false;
    do {
      const some = ids.splice(0, mostAtOnce);
      for (const id of some) untold.delete(id);
      try {
        await mark(some);
      } catch (cause) {
        for (const id of some) untold.add(id);
        throw cause;
      }
    } while (ids.length);
    return true;
  }

  return { arrived, report };
}
