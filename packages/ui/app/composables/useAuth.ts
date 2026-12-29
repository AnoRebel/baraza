import type {
  CurrentPermissions,
  RegisterRequest,
  SecondFactorResult,
  Session,
  SetupStatus,
  SignInOutcome,
  SignInRequest,
  SignInResult,
  User,
} from "@baraza/types";
import { isApiError, needsSecondFactor } from "@baraza/types";
import { moveOutbox, useOutboxQueue } from "#layers/ui/app/composables/useOutbox";
import { draftsKey, dropDrafts, moveDrafts } from "#layers/ui/app/lib/drafts-key";
import { forgetLastSeen } from "#layers/ui/app/lib/lastseen-store";
import { forgetColours } from "#layers/ui/app/lib/theme";

/*
 * rememberedUserKey holds who was last signed in.
 *
 * Only what is needed to draw the interface before the server has been
 * reached. Not a credential: the session lives in an HttpOnly cookie no script
 * here can read, and the server checks every request regardless of what this
 * says.
 */
const rememberedUserKey = "baraza.user";

/**
 * The signed-in user and what they may do.
 *
 * Held in Nuxt state rather than a module-level ref so that each request has
 * its own, and so the value survives navigation without a refetch.
 */
export function useAuth() {
  const api = useApi();

  const user = useState<User | null>("auth.user", () => null);

  const outboxQueue = useOutboxQueue();

  /*
   * The last identity the server confirmed.
   *
   * Kept so that opening the application with no connection shows the person
   * their conversations rather than a sign-in form. It is not a credential and
   * grants nothing: the session cookie is HttpOnly and every request is
   * checked by the server regardless. This only decides what to draw before
   * the server has been heard from.
   */
  function remembered(): User | null {
    if (import.meta.server) return null;

    try {
      const stored = localStorage.getItem(rememberedUserKey);
      return stored ? (JSON.parse(stored) as User) : null;
    } catch {
      return null;
    }
  }

  function remember(who: User | null) {
    if (import.meta.server) return;

    /*
     * What was kept to read offline belongs to whoever was here: gone once
     * they have signed out, once their session has ended by itself, and before
     * anybody else is let in. So do their colours, which nobody can choose
     * before they have signed in. What they were writing is the only copy
     * there is, so it stays for them until they sign out.
     */
    const before = remembered();
    if (before?.id !== who?.id) {
      forgetLastSeen();
      forgetColours();
      // Nobody knows whose these were.
      if (who) dropDrafts(draftsKey());
    } else if (before && who && before.address !== who.address) {
      // The same person, under a new username.
      moveDrafts(draftsKey(before.address), draftsKey(who.address));
      moveOutbox(outboxQueue, before.address, who.address);
    }

    try {
      if (who) localStorage.setItem(rememberedUserKey, JSON.stringify(who));
      else localStorage.removeItem(rememberedUserKey);
    } catch {
      // A private window, or storage that is full. The application still
      // works; it simply asks the server again on every load.
    }
  }
  const permissions = useState<string[]>("auth.permissions", () => []);
  const ready = useState<boolean>("auth.ready", () => false);

  /*
   * Which question about who is signed in was asked last, and which is
   * answered. An answer can be overtaken: by a later one, or by somebody
   * signing in or out meanwhile, whose session it is then not about.
   */
  const asked = useState<number>("auth.asked", () => 0);
  const answered = useState<number>("auth.answered", () => 0);
  const settle = () => (answered.value = ++asked.value);

  const signedIn = computed(() => user.value !== null);

  /**
   * Reports whether the user holds a permission.
   *
   * This decides only what to show. Every action is checked again on the
   * server, so a client that gets this wrong cannot grant itself anything.
   */
  function can(permission: string): boolean {
    return permissions.value.includes(permission);
  }

  /**
   * Loads the current user, if the browser holds a valid session.
   *
   * The address is of whoever the session was given to, where that is known: out
   * of reach, nobody else who was here last is taken for them.
   */
  async function refresh(address?: string): Promise<void> {
    // Drafts were once kept without a name, and only for the person here last.
    const last = remembered();
    if (last) moveDrafts(draftsKey(), draftsKey(last.address));
    const mine = ++asked.value;
    const overtaken = () => mine < answered.value;
    try {
      const me = await api.get<User>("/api/me");
      if (overtaken()) return;
      // Something that answers anything with anything is no baraza saying who
      // somebody is, and has said nothing about the session either.
      if (!me?.address) throw new TypeError("no baraza answered");
      answered.value = mine;
      user.value = me;
      remember(me);
      const held = await api.get<CurrentPermissions>("/api/me/permissions");
      if (overtaken()) return;
      permissions.value = held.permissions;
    } catch (cause) {
      if (overtaken()) return;
      answered.value = mine;
      /*
       * A server that could not be reached, that failed, or that asked to be
       * left alone for a while has not said anything about the session, so
       * nothing here is entitled to conclude it ended.
       *
       * Signing somebody out because their train went into a tunnel loses
       * their place, and — worse — the queued messages they composed while it
       * was down, because the sign-in page has no conversation to hold them.
       * What was last known stays until the server contradicts it.
       */
      // Forbidden is the answer to a guest of a call, who is nobody here.
      if (!isApiError(cause) || !["unauthenticated", "forbidden"].includes(cause.code)) {
        // What was last known, so a reload with no connection is not read as
        // somebody having been signed out.
        const last = remembered();
        user.value = address && last?.address !== address ? null : last;
        return;
      }

      /*
        Not signed in, or the session has expired. Either way the server has
        said so, which is the only thing entitled to clear what was remembered.
      */
      user.value = null;
      permissions.value = [];
      remember(null);
    } finally {
      ready.value = true;
    }
  }

  /**
   * Signing in, which does not always finish.
   *
   * Where the account has a second factor the password is only the first half,
   * and what comes back is a ticket rather than a session. The outcome is
   * returned rather than swallowed so a caller can tell the two apart — a
   * caller that assumed a session would carry on as though somebody were
   * signed in when they are not.
   */
  async function signIn(credentials: SignInRequest): Promise<SignInOutcome> {
    const outcome = await api.post<SignInOutcome>("/api/auth/signin", credentials);

    if (needsSecondFactor(outcome)) return outcome;

    await adopt(outcome);
    return outcome;
  }

  /**
   * Completing a sign-in that owed a second factor.
   *
   * The ticket identifies which sign-in; the code is either the app's six
   * digits or one off the printed list, and the server tries both rather than
   * asking somebody in the middle of an emergency to say which they are using.
   */
  async function completeSecondFactor(ticket: string, code: string): Promise<SecondFactorResult> {
    const result = await api.post<SecondFactorResult>("/api/auth/second-factor", {
      ticket,
      code,
    });

    await adopt(result);
    return result;
  }

  /** Taking on a session the server has just issued. */
  async function adopt(result: SignInResult) {
    settle();
    user.value = result.user;
    remember(result.user);
    const held = await api.get<CurrentPermissions>("/api/me/permissions");
    permissions.value = held.permissions;
  }

  async function register(details: RegisterRequest): Promise<void> {
    await api.post<User>("/api/auth/register", details);
    // A brand-new account cannot already have a second factor, so this cannot
    // come back owing one.
    await signIn({ username: details.username, password: details.password });
  }

  async function signOut(): Promise<void> {
    try {
      await api.post("/api/auth/signout");
    } finally {
      settle();
      // Cleared even if the request fails: the session may already be gone,
      // and leaving the interface showing a signed-in state would be worse.
      // Somebody who signed out has said what they want, connection or not.
      if (user.value) {
        dropDrafts(draftsKey(user.value.address));
        // For what each client keeps of theirs: `user` is null as well when a
        // session ends by itself, which forgets nothing they wrote.
        window.dispatchEvent(new CustomEvent("baraza:signed-out", { detail: user.value.id }));
      }
      dropDrafts(draftsKey());
      remember(null);
      user.value = null;
      permissions.value = [];
    }
  }

  /**
   * Nobody is here, as before anybody has signed in, though they may still be
   * signed in at the server that is being left for another. So all that is kept
   * for them stays.
   */
  function leave() {
    settle();
    user.value = null;
    permissions.value = [];
  }

  async function setupStatus(): Promise<SetupStatus> {
    return api.get<SetupStatus>("/api/setup");
  }

  async function completeSetup(details: RegisterRequest): Promise<void> {
    await api.post<User>("/api/setup", details);
    await signIn({ username: details.username, password: details.password });
  }

  async function listSessions(): Promise<Session[]> {
    return api.get<Session[]>("/api/me/sessions");
  }

  async function revokeSession(id: string): Promise<void> {
    await api.delete(`/api/me/sessions/${id}`);
  }

  return {
    user: readonly(user),
    permissions: readonly(permissions),
    ready: readonly(ready),
    signedIn,
    can,
    refresh,
    signIn,
    completeSecondFactor,
    register,
    signOut,
    leave,
    setupStatus,
    completeSetup,
    listSessions,
    revokeSession,
  };
}
