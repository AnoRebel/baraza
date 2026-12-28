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
  asking?: Promise<void>;
  saving: boolean;
  /** Changes of picture, which wait for one another. */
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
      saving: false,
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
    mine.held = held;
    keep(mine);
    if (isHere(mine)) {
      window.dispatchEvent(new CustomEvent("baraza:chat-picture", { detail: held.picture }));
    }
  }

  /** Asks what the account holds, once for everybody waiting and until it answers. */
  function ask(mine: Chats): Promise<void> {
    if (mine.known || !isHere(mine)) return Promise.resolve();
    mine.asking ??= api
      .get<ChatLook>(LOOK)
      .then((held) => {
        mine.known = true;
        hold(mine, { ...UNCHOSEN, ...held });
      })
      // Offline still has what this browser keeps.
      .catch(() => {})
      .finally(() => (mine.asking = undefined));
    return mine.asking;
  }

  /**
   * Sends what was chosen, once the account has been asked: it keeps a look
   * whole, and the rest of it has to be what was there.
   *
   * One at a time and always the latest, since two sent together may arrive in
   * either order. What cannot be sent stays, for the next choice, the next
   * time a conversation is opened, or the network coming back.
   */
  async function send(mine: Chats) {
    if (!mine.who || mine.saving) return;
    mine.saving = true;
    try {
      await ask(mine);
      while (mine.known && isHere(mine) && Object.keys(mine.unsent).length) {
        const sent = mine.unsent;
        const whole = { ...mine.held, ...sent };
        try {
          await api.put(LOOK, whole);
          mine.held = { ...whole, picture: mine.held.picture };
        } catch (cause) {
          // Unreachable, or only for now. A look it will not have is not
          // offered again, and what it holds instead is what is shown.
          if (!isApiError(cause) || cause.code !== "invalid") return;
          mine.known = false;
        }
        // Less what was chosen again meanwhile.
        mine.unsent = Object.fromEntries(
          Object.entries(mine.unsent).filter(
            ([name, value]) => value !== sent[name as keyof ChatLook],
          ),
        );
        keep(mine);
        await ask(mine);
      }
    } finally {
      mine.saving = false;
    }
  }

  /** Changes some of it, shown at once. Where the picture is comes from the server alone. */
  function set(change: Partial<Omit<ChatLook, "picture">>) {
    choose(chats.value, change);
  }

  function choose(mine: Chats, change: Partial<ChatLook>) {
    if ("background" in change) mine.turns++;
    mine.unsent = { ...mine.unsent, ...change };
    keep(mine);
    void send(mine);
  }

  /** Runs a change of picture after those before it, whether or not they worked. */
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
   */
  function setPicture(picture: Blob): Promise<void> {
    const { turns } = chats.value;
    return inTurn(async (mine) => {
      const image = await base64(picture);
      await ask(mine);
      if (!isHere(mine)) return;
      const { url } = await api.put<{ url: string }>(PICTURE, { image });
      if (!isHere(mine)) return;
      hold(mine, { ...mine.held, picture: url });
      if (mine.turns === turns) choose(mine, { background: "picture" });
    });
  }

  /** Deletes the picture, and goes back to a plain background where it was in use. */
  function removePicture(): Promise<void> {
    return inTurn(async (mine) => {
      await ask(mine);
      if (!isHere(mine) || !mine.held.picture) return;
      await api.delete(PICTURE);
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
  const drawn = computed(() => drawLook(look.value, wanted.value && loaded.value?.address));

  // Signing in and out does not load the page again.
  watch(
    () => user.value?.id,
    (who) => {
      if (chats.value.who !== who) {
        chats.value = open(who);
        loaded.value = undefined;
      }
      void send(chats.value);
    },
    { immediate: true },
  );

  useEventListener(window, "online", () => void send(chats.value));

  /*
   * Put on only once it is there and ready to be drawn, so that one that has
   * gone, or cannot be reached, is a plain background. Until then the one
   * before it stays.
   */
  watch(
    wanted,
    async (address) => {
      if (!address || loaded.value?.address === address) return;
      const image = new Image();
      image.src = address;
      const there = await image.decode().then(
        () => true,
        () => false,
      );
      if (wanted.value === address) loaded.value = there ? { address, image } : undefined;
    },
    { immediate: true },
  );

  return { look, drawn, set, setPicture, removePicture, reset };
}

function base64(file: Blob): Promise<string> {
  return new Promise((resolve, reject) => {
    const reader = new FileReader();
    reader.onload = () => resolve((reader.result as string).split(",")[1] ?? "");
    reader.onerror = () => reject(reader.error);
    reader.readAsDataURL(file);
  });
}
