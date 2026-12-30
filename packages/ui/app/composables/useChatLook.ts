import { isApiError, type ChatLook } from "@baraza/types";
import { useEventListener } from "@vueuse/core";

import "#layers/ui/app/assets/css/chat-look.css";
import { drawLook, UNCHOSEN } from "#layers/ui/app/lib/chat-look";
import { CHATS_STORAGE_KEY } from "#layers/ui/app/lib/theme";

/** One person's look, and how far what they chose has got. */
interface Chats {
  who?: string;
  /** What the account holds, as far as is known here. */
  held: ChatLook;
  /**
   * What was chosen here and the account has not taken yet. Kept in the
   * browser with the rest, so that a page closed at once loses nothing.
   */
  unsent: Partial<ChatLook>;
  /** Whether the account has answered since this page was opened. */
  known: boolean;
  /** Whatever is being sent, which the next thing waits for. */
  changing: Promise<unknown>;
  /** How many times a background was chosen. */
  turns: number;
}

const LOOK = "/api/me/preferences/chats";
const PICTURE = "/api/me/chat-background";

/**
 * How somebody has their own chats look, here and on their account.
 *
 * Kept in this browser too, so a conversation opens in it at once, and by
 * whose it is, so that the next person to sign in is never shown it. Loaded
 * with the first conversation or with the settings, and never before.
 *
 * `drawn` goes on whatever scrolls the messages, with v-bind.
 */
export function useChatLook() {
  const api = useApi();
  const mediaUrl = useMediaUrl();
  const user = useState<{ id: string } | null>("auth.user", () => null);
  const chats = useState<Chats>("chats", () => open(user.value?.id));
  /** The picture that has loaded, held on to so that it is drawn at once again. */
  const loaded = useState<{ address: string; image: HTMLImageElement } | undefined>(
    "chats-picture",
    () => undefined,
  );

  /** What this browser keeps for somebody, or nothing where it is not theirs. */
  function open(who: string | undefined): Chats {
    let kept: Partial<Chats> = {};
    try {
      kept = JSON.parse(localStorage.getItem(CHATS_STORAGE_KEY) ?? "{}") as Partial<Chats>;
    } catch {
      // Nothing that can be read is nothing kept.
    }
    const theirs = who !== undefined && kept.who === who;
    return {
      who,
      held: { ...UNCHOSEN, ...(theirs && kept.held) },
      unsent: { ...(theirs && kept.unsent) },
      known: false,
      changing: Promise.resolve(),
      turns: 0,
    };
  }

  /** Whether they are still the one signed in: an answer may come after they left. */
  const isHere = (mine: Chats) => chats.value === mine && user.value?.id === mine.who;

  function keep(mine: Chats) {
    if (!mine.who || !isHere(mine)) return;
    try {
      const { who, held, unsent } = mine;
      localStorage.setItem(CHATS_STORAGE_KEY, JSON.stringify({ who, held, unsent }));
    } catch {
      // A private window may refuse. It still applies until the page is closed.
    }
  }

  /** Takes what the account holds. Which picture that is goes to the web client's kept-attachments plugin. */
  function hold(mine: Chats, held: ChatLook) {
    const news = !mine.known || held.picture !== mine.held.picture;
    mine.held = held;
    keep(mine);
    if (news && isHere(mine)) {
      window.dispatchEvent(new CustomEvent("baraza:chat-picture", { detail: held.picture }));
    }
  }

  /*
   * Whose it is goes with everything asked of the account. Somebody else may
   * have signed in here in another window, where the server refuses it: they
   * are not to have this look, nor this page theirs.
   */
  const whose = ({ who }: Chats) => new URLSearchParams({ from: who ?? "" });

  /** Reads what the account holds, and says whether it answered while its owner was here. */
  async function read(mine: Chats): Promise<boolean> {
    try {
      const held = await api.get<ChatLook>(`${LOOK}?${whose(mine)}`);
      if (!isHere(mine)) return false;
      hold(mine, { ...UNCHOSEN, ...held });
      return (mine.known = true);
    } catch {
      // Offline still has what this browser keeps.
      return false;
    }
  }

  /**
   * Sends what was chosen here, on top of what the account holds by now: it
   * keeps a look whole, and the rest may have been chosen on another device
   * since this page was opened.
   *
   * One at a time and always the latest, since two sent together may arrive in
   * either order. What cannot be sent stays, for the next choice, the next
   * time a conversation is opened, or the network coming back.
   */
  async function save(mine: Chats) {
    if (!mine.who || !isHere(mine)) return;
    if (!mine.known) await read(mine);
    let refused = false;
    while (Object.keys(mine.unsent).length && (await read(mine))) {
      const sent = mine.unsent;
      const whole = { ...mine.held, ...sent };
      // A picture that was deleted elsewhere cannot be chosen, and does not
      // take the rest of what was chosen with it.
      if (whole.background === "picture" && !whole.picture) whole.background = "";
      try {
        await api.put(LOOK, { ...whole, from: mine.who });
        mine.held = { ...whole, picture: mine.held.picture };
      } catch (cause) {
        // Unreachable, or only for now, as while somebody else is signed in.
        if (!isApiError(cause) || cause.code !== "invalid" || cause.status === 412) return;
        // The account may have changed between the two, so it is asked once
        // more. A look it still will not have is not offered again, and what
        // it holds instead is what is shown.
        if (!refused) {
          refused = true;
          continue;
        }
      }
      refused = false;
      // Less what was chosen again meanwhile.
      mine.unsent = Object.fromEntries(
        Object.entries(mine.unsent).filter(
          ([name, value]) => value !== sent[name as keyof ChatLook],
        ),
      );
      keep(mine);
    }
  }

  /** In turn with changes of picture, so that neither reads what the other is about to change. */
  const send = () => void inTurn(save);

  /**
   * Asks the account again, for a screen that opens on what was read some time
   * ago. A choice still waiting here is laid over the answer, and then sent.
   */
  function refresh() {
    // Not read yet, which sending does first.
    if (!chats.value.known) return send();
    void inTurn(async (mine) => {
      if (!mine.who || !isHere(mine)) return;
      await read(mine);
      await save(mine);
    });
  }

  /** Changes some of it, shown at once. Where the picture is comes from the server alone. */
  function set(change: Partial<Omit<ChatLook, "picture">>) {
    choose(chats.value, change);
  }

  function choose(mine: Chats, change: Partial<ChatLook>) {
    if ("background" in change) mine.turns++;
    mine.unsent = { ...mine.unsent, ...change };
    keep(mine);
    send();
  }

  /** Runs something after whatever is being sent, whether or not that works. */
  function inTurn(change: (mine: Chats) => Promise<void>): Promise<void> {
    const mine = chats.value;
    const done = mine.changing.catch(() => {}).then(() => change(mine));
    mine.changing = done;
    return done;
  }

  /**
   * Keeps a picture and puts it behind their chats, unless another background
   * was chosen while it was on its way. Rejects with why it was refused, and
   * then nothing has changed.
   *
   * Taken while it is still being drawn, so that its place among what else is
   * chosen is where it was asked for.
   */
  function setPicture(picture: Blob | Promise<Blob>): Promise<void> {
    const { turns } = chats.value;
    const read = Promise.resolve(picture).then(base64);
    // Said below, once its turn comes.
    read.catch(() => {});
    return inTurn(async (mine) => {
      const image = await read;
      if (!isHere(mine)) return;
      const { url } = await api.put<{ url: string }>(PICTURE, { image, from: mine.who });
      if (!isHere(mine)) return;
      hold(mine, { ...mine.held, picture: url });
      if (mine.turns === turns) choose(mine, { background: "picture" });
    });
  }

  /** Deletes the picture, and goes back to a plain background where it was in use. */
  function removePicture(): Promise<void> {
    return inTurn(async (mine) => {
      await read(mine);
      if (!isHere(mine) || !mine.held.picture) return;
      await api.delete(`${PICTURE}?${whose(mine)}`);
      if (!isHere(mine)) return;
      hold(mine, { ...mine.held, picture: "" });
      if (look.value.background === "picture") choose(mine, { background: "" });
    });
  }

  /** Back to the normal look, the picture deleted too. */
  function reset(): Promise<void> {
    const { picture: _, ...nothing } = UNCHOSEN;
    set(nothing);
    return removePicture();
  }

  /** What to draw: nothing from the moment its owner is not the one here. */
  const look = computed<ChatLook>(() => {
    const { who, held, unsent } = chats.value;
    return who === user.value?.id ? { ...held, ...unsent } : UNCHOSEN;
  });

  const wanted = computed(() =>
    look.value.background === "picture" ? mediaUrl(look.value.picture) : "",
  );
  /** The picture's address once it can be drawn, where it is what is chosen. */
  const picture = computed(() => (wanted.value && loaded.value?.address) || "");
  const drawn = computed(() => drawLook(look.value, picture.value));

  // Signing in and out does not load the page again.
  watch(
    () => user.value?.id,
    (who) => {
      if (chats.value.who !== who) {
        chats.value = open(who);
        loaded.value = undefined;
      }
      send();
    },
    { immediate: true },
  );

  /*
   * Put on only once it is there and ready to be drawn, so that one that has
   * gone, or cannot be reached, is a plain background. Until then the one
   * before it stays.
   */
  async function load() {
    const address = wanted.value;
    const isLoaded = () => loaded.value?.address === address;
    if (!address || isLoaded()) return;
    const image = new Image();
    image.src = address;
    const there = await image.decode().then(
      () => true,
      () => false,
    );
    // Asked for twice, it may be there from the other time.
    if (wanted.value === address && !isLoaded())
      loaded.value = there ? { address, image } : undefined;
  }
  watch(wanted, load, { immediate: true });

  useEventListener(window, "online", () => {
    send();
    void load();
  });

  return { look, drawn, picture, refresh, set, setPicture, removePicture, reset };
}

function base64(file: Blob): Promise<string> {
  return new Promise((resolve, reject) => {
    const reader = new FileReader();
    reader.onload = () => resolve((reader.result as string).split(",")[1] ?? "");
    reader.onerror = () => reject(reader.error);
    reader.readAsDataURL(file);
  });
}
