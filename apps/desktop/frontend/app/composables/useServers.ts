import * as Api from "#bindings/api";

/**
 * The servers this client knows about, and which one it is talking to.
 *
 * Only the desktop client has this. A browser is already at a server — the one
 * that served it — so there is nothing to choose; here the application is
 * installed once and may be pointed at a community server, an employer's, or
 * one somebody runs at home.
 *
 * The Go side holds the sessions, one per server. Switching is picking a
 * different one rather than signing in again, and this is the interface's view
 * of that.
 */

/** A server, as the interface shows it. */
export interface KnownServer {
  /** The checked origin, which is also its identity. */
  url: string;
  /** Whether this is the one requests currently go to. */
  current: boolean;
}

/** Why one was not added. */
export interface AddFailure {
  /**
   * "unsure" where something answered and did not say that it is a baraza,
   * as a private one does not, and "noAnswer" where nothing did. "stopped"
   * and "busy" are as `held` said. "leads" is where the address leads to
   * another, which is a baraza, and "unsure" may come with one too. "unencrypted" and "unreadable" are what
   * ParseAddress refuses.
   */
  reason:
    "refused" | "unencrypted" | "unreadable" | "unsure" | "noAnswer" | "leads" | "stopped" | "busy";
  /** What went wrong, in words somebody can act on, where it was refused. */
  message: string;
  /** The other address, where it leads to one. */
  to?: string;
}

/** As Go says it in address.go, which is all that comes from there of an error. */
function reasonOf(message: string): AddFailure["reason"] {
  if (message.includes("nothing answered at")) return "noAnswer";
  if (!message.includes("insecure address")) return "refused";
  return message.includes("unencrypted") ? "unencrypted" : "unreadable";
}

interface Adding {
  /** Somebody was told that it may not be a baraza, and wants it all the same. */
  anyway?: boolean;
  /** What keeps them here after all, once it has answered. */
  held?: () => "stopped" | "busy" | undefined;
}

export function useServers() {
  const servers = useState<KnownServer[]>("servers", () => []);
  const loading = useState("servers-loading", () => false);
  // What it is called, what it offers and its address, which are the last
  // one's until asked again. Not waited for: one that is slow to say so can
  // still be signed in to.
  const { askAgain } = useServerInfo();
  const { leave } = useAuth();

  /** Reads the list back from Go, which is where the truth is. */
  async function refresh() {
    const [known, current] = await Promise.all([
      Api.Service.Servers(),
      Api.Service.CurrentServer(),
    ]);

    servers.value = (known ?? []).map((url) => ({ url, current: url === current }));
  }

  /** The one on the list at this address, which may be written there in another way. */
  async function listed(address: string) {
    await refresh();
    const text = address.trim();
    const origin = URL.parse(text.includes("://") ? text : `https://${text}`)?.origin;
    return servers.value.find((server) => new URL(server.url).origin === origin);
  }

  /**
   * Adds a server, or explains why not.
   *
   * The refusal comes from Go rather than being decided here: these bindings
   * are the only way in, and a check in the interface would be one a program
   * calling them could skip. What the interface does is show the reason.
   *
   * Returns the failure rather than throwing, because an address somebody
   * mistyped is something they can correct — not an error in the application.
   */
  async function add(address: string, { anyway, held }: Adding = {}): Promise<AddFailure | null> {
    loading.value = true;

    try {
      const server = await listed(address);
      const before = await Api.Service.CurrentServer();
      /*
       * Reachability first, so somebody who mistyped a name is told that
       * rather than being sent to a sign-in form that fails for a reason it
       * cannot explain. A refused address never gets this far: Reachable
       * checks it before trying to connect. One on the list has been through
       * this, and may not say what it is to a stranger.
       */
      const found: Api.Found =
        server || anyway ? { baraza: true } : await Api.Service.Reachable(address);
      // It may have taken its time, and they may have begun something
      // meanwhile, or gone to another baraza.
      const moved = (await Api.Service.CurrentServer()) !== before;
      const reason = held?.() ?? (moved ? "stopped" : undefined);
      if (reason) return { reason, message: "" };
      if (!found.baraza) return { reason: "unsure", message: "", to: found.leadsTo };
      if (found.leadsTo) return { reason: "leads", message: "", to: found.leadsTo };
      await use(server?.url ?? address);
      return null;
    } catch (error) {
      const message = error instanceof Error ? error.message : String(error);
      return { reason: reasonOf(message), message };
    } finally {
      loading.value = false;
    }
  }

  /**
   * Points requests at one already added.
   *
   * Whoever is here is at the one before, so they are let go of first: nothing
   * of theirs is sent from this moment, and what waits goes on waiting for
   * them. Signing in there says who is here.
   */
  async function use(url: string) {
    leave();
    await Api.Service.UseServer(url);
    void askAgain();
    await refresh();
  }

  /** Removes one, and the session held for it, which may change to another. */
  async function forget(url: string) {
    const before = await Api.Service.CurrentServer();
    if (before === url) leave();
    await Api.Service.ForgetServer(url);
    if ((await Api.Service.CurrentServer()) !== before) void askAgain();
    await refresh();
  }

  return { servers, loading, refresh, listed, add, use, forget };
}
