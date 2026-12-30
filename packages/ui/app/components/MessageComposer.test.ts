// @vitest-environment jsdom
import { join } from "node:path";

import * as vue from "vue";
import { ApiError, isApiError } from "@baraza/types";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";

import { compileComponent, settled, showComponent } from "#layers/ui/app/lib/testing/compile";
import * as keys from "#layers/ui/app/lib/composer-keys";
import * as notSent from "#layers/ui/app/lib/not-sent";
import * as timeline from "#layers/ui/app/lib/timeline";
import { useDrafts } from "#layers/ui/app/composables/useDraft";

/*
 * What becomes of the words in a message box while others are on their way out
 * of it, or into it.
 */

for (const name of ["ref", "computed", "watch", "nextTick", "onBeforeUnmount", "useId"] as const) {
  vi.stubGlobal(name, vue[name]);
}
const say = (key: string) => key;
const user = vue.ref({ address: "@amina@hapa.example" });
let scheduled: () => Promise<void> = async () => {};
vi.stubGlobal("useI18n", () => ({ $t: say, $ts: say, $localeRoute: (to: object) => to }));
vi.stubGlobal("useAuth", () => ({ user }));
vi.stubGlobal("useDrafts", useDrafts);
vi.stubGlobal("useRooms", () => ({ startTyping: async () => {}, schedule: () => scheduled() }));
vi.stubGlobal("useInterfacePreferences", () => ({
  shortcuts: vue.ref(true),
  formattingToolbar: vue.ref(false),
}));
vi.stubGlobal("useTypingPreference", () => ({ load: async () => {}, sends: vue.ref(false) }));
vi.stubGlobal("useScheduled", () => ({ refresh: async () => {} }));
vi.stubGlobal("useUploads", () => ({
  uploads: vue.ref([]),
  completed: vue.ref([]),
  clearFinished: () => {},
}));
vi.stubGlobal("useMediaFetch", () => async () => new Blob());
vi.stubGlobal("useImageResize", () => ({ resize: async (file: File) => file, presets: {} }));
vi.stubGlobal("useEventListener", () => {});
vi.stubGlobal("useThrottleFn", (run: () => void) => run);
vi.stubGlobal("useAttachmentQuota", () => ({ quota: vue.ref(null), load: async () => {} }));

const part = (tag: string) =>
  vue.defineComponent(
    (_, { slots }) =>
      () =>
        vue.h(tag, { type: "button" }, slots.default?.()),
  );
const icons = new Proxy({}, { get: () => part("i") });
const MessageComposer = compileComponent(join(import.meta.dirname, "MessageComposer.vue"), {
  "@vueuse/core": { useElementSize: () => ({ width: vue.ref(0) }) },
  "#layers/ui/app/lib/names": { nameOf: () => "" },
  "@baraza/types": { isApiError },
  "#layers/ui/app/lib/not-sent": notSent,
  "lucide-vue-next": icons,
  "#layers/ui/app/components/ui/avatar": { Avatar: part("i") },
  "#layers/ui/app/components/ui/button": { Button: part("button") },
  "#layers/ui/app/components/ui/spinner": { Spinner: part("i") },
  "#layers/ui/app/lib/composer-keys": keys,
  "#layers/ui/app/lib/timeline": timeline,
  "#layers/ui/app/lib/sizes": { readableSize: String },
});
const parts = {
  ScheduleDialog: vue.defineComponent(
    (_, { emit }) =>
      () =>
        vue.h("button", { id: "tomorrow", onClick: () => emit("schedule", new Date()) }),
    { emits: ["schedule"] },
  ),
  UploadTray: part("i"),
};

interface Sent {
  body: string;
  clientToken: string;
}
/** A message box, and how whatever it sends ends. */
function box(draftKey = "room") {
  const sent: Sent[] = [];
  let end = { yes: () => {}, no: (_ = new Error("no")) => {} };
  const send = (message: Sent) => {
    sent.push(message);
    return new Promise<void>((yes, no) => (end = { yes, no: (why = new Error("no")) => no(why) }));
  };
  const said: string[] = [];
  const onError = (words: string) => said.push(words);
  const { root, given, close } = showComponent(
    MessageComposer,
    { roomId: draftKey, draftKey, placeholder: "Message", send, onError },
    parts,
  );
  shown.push(close);
  const text = root.querySelector("textarea")!;
  return {
    root,
    given,
    close,
    sent,
    words: () => text.value,
    async write(words: string) {
      text.value = words;
      text.dispatchEvent(new Event("input"));
      await settled();
    },
    async submit() {
      root.querySelector("form")!.dispatchEvent(new Event("submit", { cancelable: true }));
      await settled();
    },
    said,
    async ends(how: "yes" | "no", why?: Error) {
      if (how === "yes") end.yes();
      else end.no(why);
      await settled();
    },
  };
}

let shown: Array<() => void> = [];
afterEach(() => {
  for (const close of shown) close();
  shown = [];
});

beforeEach(() => {
  localStorage.clear();
  scheduled = async () => {};
});

describe("words added from outside", () => {
  it("are shown in a message box that is already on the page", async () => {
    const { words, write } = box();
    await write("about the hall");
    useDrafts().add("room", "on my way");
    await settled();
    expect(words()).toBe("about the hall\non my way");
  });

  it("leave what is in the box, where another window has stored something else", async () => {
    const { words, write } = box();
    await write("in this window");
    const [key] = Object.keys(localStorage).filter((name) => name.startsWith("baraza.drafts"));
    localStorage.setItem(key!, JSON.stringify({ room: "in the other" }));
    useDrafts().add("room", "on my way");
    await settled();
    expect(words()).toBe("in this window\non my way");
  });

  it("are not shown in another conversation's", async () => {
    const { words, write } = box();
    await write("about the hall");
    useDrafts().add("another", "on my way");
    await settled();
    expect(words()).toBe("about the hall");
  });

  it("leave the other message boxes on the page as they are", async () => {
    const thread = box("room/thread/$root");
    await thread.write("in this window");
    const room = box();
    await room.write("about the hall");
    const [key] = Object.keys(localStorage).filter((name) => name.startsWith("baraza.drafts"));
    const inTheOther = () =>
      localStorage.setItem(
        key!,
        JSON.stringify({
          ...JSON.parse(localStorage.getItem(key!)!),
          "room/thread/$root": "in the other",
        }),
      );
    inTheOther();
    // Both at once: each box hears of its own.
    useDrafts().add("room", "on my way");
    useDrafts().add("elsewhere", "not here");
    await settled();
    expect([room.words(), thread.words()]).toEqual(["about the hall\non my way", "in this window"]);

    await room.submit();
    inTheOther();
    await room.ends("no");
    expect([room.words(), thread.words()]).toEqual(["about the hall\non my way", "in this window"]);
  });

  it.each(["yes", "no"] as const)("stay when what was being sent ends with %s", async (how) => {
    const { words, write, submit, ends } = box();
    await write("first");
    await submit();
    useDrafts().add("room", "second");
    await settled();
    await ends(how);
    expect(words()).toBe(how === "yes" ? "second" : "first\nsecond");
    expect(useDrafts().of("room")).toBe(words());
  });

  it.each(["yes", "no"] as const)("stay when a schedule ends with %s", async (how) => {
    let end = { yes: () => {}, no: (_: Error) => {} };
    scheduled = () => new Promise((yes, no) => (end = { yes, no }));
    const { root, words, write } = box();
    await write("first");
    // Its own button opens the dialog, which names the time.
    root.querySelector<HTMLElement>('[title="room.sendLater"]')!.click();
    await settled();
    root.querySelector<HTMLElement>("#tomorrow")!.click();
    await settled();
    useDrafts().add("room", "second");
    await settled();
    end[how](new Error("no"));
    await settled();
    expect(words()).toBe(how === "yes" ? "second" : "first\nsecond");
  });
});

describe("words that are refused", () => {
  const refusal = (status: number) =>
    new ApiError({ code: "invalid", message: "in the server's English" }, status);

  it("are said to be, in the words of whoever wrote them", async () => {
    const { said, write, submit, ends } = box();
    for (const status of [422, 412, 418]) {
      await write("first");
      await submit();
      await ends("no", refusal(status));
    }
    expect(said).toEqual(["room.why.words", "room.why.somebodyElse", "room.couldNotSend"]);
  });

  it("are said to be when they were for later, too", async () => {
    const { root, said, write } = box();
    for (const status of [403, 400]) {
      scheduled = async () => {
        throw refusal(status);
      };
      await write("first");
      root.querySelector<HTMLElement>('[title="room.sendLater"]')!.click();
      await settled();
      root.querySelector<HTMLElement>("#tomorrow")!.click();
      await settled();
    }
    expect(said).toEqual(["notification.actions.cannotWriteHere", "room.couldNotSchedule"]);
  });

  it("go back where they came from, whatever is open by then", async () => {
    const { given, words, write, submit, ends } = box();
    await write("first");
    await submit();
    Object.assign(given, { roomId: "another", draftKey: "another" });
    await settled();
    await write("something else");
    await ends("no");
    expect(words()).toBe("something else");
    expect(useDrafts().of("room")).toBe("first");
  });

  it("go back when the message box has gone", async () => {
    const { close, write, submit, ends } = box();
    await write("first");
    await submit();
    close();
    await ends("no");
    expect(useDrafts().of("room")).toBe("first");
  });

  it("are sent again under the token they had, unless they change", async () => {
    useDrafts().add("room", "on my way", "from-the-notification");
    const { sent, write, submit, ends } = box();
    await submit();
    await ends("no");
    await submit();
    await ends("no");
    await write("on my way now");
    await submit();
    expect(sent.map(({ clientToken }) => clientToken === "from-the-notification")).toEqual([
      true,
      true,
      false,
    ]);
  });
});
