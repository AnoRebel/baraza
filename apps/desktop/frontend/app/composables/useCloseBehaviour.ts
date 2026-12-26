import { Events } from "@wailsio/runtime";

import { menuEvents } from "~/lib/menu-events";

const storageKey = "baraza-closing";

/**
 * What closing the window does.
 *
 * Two reasonable answers, and which one somebody wants is not knowable: for a
 * chat client left open all day, closing means "off my screen"; for somebody
 * who opens it to read something, it means done. So the first close asks, and
 * every one after does what was chosen.
 *
 * The answer is kept on the Go side, which is where the decision has to be
 * made — while the window is closing, which is too late to ask across a
 * boundary and wait.
 */
export function useCloseBehaviour() {
  const asking = useState("close-behaviour-asking", () => false);
  // What was chosen, or null for somebody who has not been asked yet.
  const chosen = useState<"tray" | "quit" | null>("close-behaviour", () => null);

  onMounted(() => {
    const stop = Events.On(menuEvents.askCloseBehaviour, () => {
      asking.value = true;
    });

    onBeforeUnmount(() => stop());
  });

  /** Answers, and remembers so it is not asked again. */
  function choose(behaviour: "tray" | "quit") {
    asking.value = false;
    chosen.value = behaviour;

    Events.Emit(menuEvents.setCloseBehaviour, { behaviour });

    try {
      localStorage.setItem(storageKey, behaviour);
    } catch {
      // Unreadable storage means being asked again next launch, which is a
      // small cost and better than not applying the choice at all.
    }
  }

  /*
   * Told to Go on startup, so a choice made last time still applies. The Go
   * side holds it for the life of the process and has no memory of its own.
   */
  onMounted(() => {
    try {
      // What 0.2.0 kept is not gone by: it applied no answer, and took Escape
      // for one. The question is asked once more instead.
      localStorage.removeItem("baraza-close-behaviour");

      const stored = localStorage.getItem(storageKey);
      if (stored === "tray" || stored === "quit") {
        chosen.value = stored;
        Events.Emit(menuEvents.setCloseBehaviour, { behaviour: stored });
      }
    } catch {
      // Nothing stored is the state that asks, which is the right default.
    }
  });

  return { asking, chosen, choose };
}
