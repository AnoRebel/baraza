// @vitest-environment jsdom
import { join } from "node:path";

import type { Room } from "@baraza/types";
import * as reka from "reka-ui";
import * as lucide from "lucide-vue-next";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import * as vue from "vue";

import en from "../../locales/en.json";
import type { ServerInvitation } from "../composables/usePeople";
import * as dates from "../lib/dates";
import * as names from "../lib/names";
import * as share from "../lib/share";
import { compileComponent, settled, showComponent } from "../lib/testing/compile";

/* A channel's code: its own page for a public one, an invitation for a private one. */

const translate = (key: string, values: Record<string, string> = {}) =>
  String(
    key
      .split(".")
      .reduce<unknown>((at, part) => (at as Record<string, unknown> | undefined)?.[part], en) ??
      key,
  ).replace(/\{(\w+)\}/g, (_, name: string) => values[name]!);
for (const name of ["computed", "onMounted", "ref", "useId", "useTemplateRef"] as const)
  vi.stubGlobal(name, vue[name]);
vi.stubGlobal("useI18n", () => ({ $t: translate, $ts: translate, $getLocale: () => "en" }));
vi.stubGlobal("useServerInfo", () => ({
  info: vue.ref({ canonicalAddress: "chat.example.org" }),
}));

const asked: { method: string; path: string; body?: unknown }[] = [];
let held: ServerInvitation[] = [];
let refuse: string | null = null;
const answer = async (method: string, path: string, body?: unknown) => {
  asked.push({ method, path, body });
  if (refuse === method) throw new Error("refused");
};
vi.stubGlobal("useApi", () => ({
  async get(path: string) {
    await answer("GET", path);
    return held.map((each) => ({ ...each }));
  },
  async post(path: string, body: { expiresInHours?: number }) {
    await answer("POST", path, body);
    const made = invitation("new", {
      expiresAt: body.expiresInHours
        ? new Date(Date.now() + body.expiresInHours * 3_600_000).toISOString()
        : undefined,
    });
    held.unshift(made);
    return { ...made, url: "https://chat.example.org/invite/secret" };
  },
  async delete(path: string) {
    await answer("DELETE", path);
    const one = held.find((each) => path.endsWith(each.id))!;
    Object.assign(one, { usable: false, revokedAt: new Date().toISOString() });
  },
}));
const { useInvitations } = await import("../composables/useInvitations");
vi.stubGlobal("useInvitations", useInvitations);

function invitation(id: string, more: Partial<ServerInvitation> = {}): ServerInvitation {
  return {
    id,
    createdBy: "neema@chat.example.org",
    uses: 3,
    usable: true,
    createdAt: "2026-12-01T09:00:00Z",
    ...more,
  };
}

const Button = vue.defineComponent({
  props: { label: String },
  setup:
    (props, { slots }) =>
    () =>
      vue.h("button", { "aria-label": props.label }, slots.default?.()),
});
/** What a dialog was given, without its drawing. */
const ShareCode = vue.defineComponent({
  props: ["open", "title", "hint", "url", "fileName"],
  emits: ["update:open"],
  setup: (props, { emit, slots }) => {
    return () =>
      vue.h("section", { "data-code": JSON.stringify(props) }, [
        slots.default?.(),
        vue.h("button", { onClick: () => emit("update:open", false) }, "Close the code"),
      ]);
  },
});
const ConfirmDialog = vue.defineComponent({
  props: ["title", "detail", "confirmLabel", "cancelLabel", "error", "busy"],
  emits: ["confirm", "cancel"],
  setup: (props, { emit }) => {
    return () =>
      vue.h("section", { "data-question": props.title }, [
        vue.h("p", props.error),
        vue.h("button", { onClick: () => emit("confirm") }, "Yes"),
      ]);
  },
});
const Select = vue.defineComponent({
  props: ["modelValue", "options", "label", "id"],
  emits: ["update:modelValue"],
  setup: (props, { emit }) => {
    return () =>
      props.options.map((each: { value: number; label: string }) =>
        vue.h(
          "button",
          {
            type: "button",
            "data-chosen": each.value === props.modelValue || undefined,
            onClick: () => emit("update:modelValue", each.value),
          },
          each.label,
        ),
      );
  },
});
const modules = {
  "lucide-vue-next": lucide,
  "reka-ui": reka,
  "#layers/ui/app/components/ui/button": { Button },
  "#layers/ui/app/components/ui/select": { Select },
  "#layers/ui/app/components/ui/field": {
    Field: vue.defineComponent({
      setup:
        (_, { slots }) =>
        () =>
          slots.default?.({ id: "how-long" }),
    }),
  },
  "#layers/ui/app/lib/dates": dates,
  "#layers/ui/app/lib/names": names,
  "#layers/ui/app/lib/share": share,
};
const here = (name: string) => join(import.meta.dirname, name);
const ChannelInvitations = compileComponent(here("ChannelInvitations.vue"), modules);
const InvitationList = compileComponent(here("InvitationList.vue"), modules);

const channel = { id: "r1", slug: "wajenzi", name: "Wajenzi", member: true } as Room;
let shown: ReturnType<typeof showComponent> | undefined;
const closed = vi.fn();
async function open(visibility: Room["visibility"], mayInvite = visibility === "private") {
  shown = showComponent(
    ChannelInvitations,
    { room: { ...channel, visibility, mayInvite }, onClose: closed },
    { ShareCode, ConfirmDialog, InvitationList },
  );
  await settled();
}
const button = (name: string) =>
  [...document.querySelectorAll("button")].find((each) => each.textContent!.trim() === name)!;
async function press(name: string) {
  button(name).click();
  await settled();
}
const code = () => {
  const drawn = document.querySelector<HTMLElement>("[data-code]");
  return drawn && JSON.parse(drawn.dataset.code!);
};

beforeEach(() => {
  asked.length = 0;
  held = [];
  refuse = null;
  vi.useFakeTimers({ now: new Date("2026-12-24T09:00:00Z"), toFake: ["Date"] });
});
afterEach(() => {
  shown?.close();
  document.body.innerHTML = "";
  closed.mockClear();
  vi.useRealTimers();
});

describe("a channel's code", () => {
  it("is a public channel's own page, and makes no invitation", async () => {
    await open("public");
    expect(code()).toMatchObject({
      title: "Wajenzi",
      url: "https://chat.example.org/rooms/r1",
      fileName: "wajenzi.png",
    });
    expect(asked).toEqual([]);
    await press("Close the code");
    expect(closed).toHaveBeenCalledOnce();
  });

  it("keeps the codes made while it was private below it, while any works", async () => {
    held = [invitation("one"), invitation("gone", { usable: false, revokedAt: "2026-12-02" })];
    await open("public", true);
    expect(code().url).toBe("https://chat.example.org/rooms/r1");
    expect(document.querySelectorAll("li")).toHaveLength(2);

    await press("Cancel invitation");
    await press("Yes");
    expect(asked.some((each) => each.method === "DELETE")).toBe(true);
    // None works any more, and the page's code is back.
    expect(code().url).toBe("https://chat.example.org/rooms/r1");
    expect(document.querySelectorAll("li")).toHaveLength(0);
    expect(document.body.textContent).not.toContain(en.invitation.made);
  });

  it("is an invitation to a private one, made only when asked for", async () => {
    await open("private");
    expect(asked).toEqual([{ method: "GET", path: "/api/rooms/r1/invitations", body: undefined }]);
    expect(code()).toBeNull();
    expect(document.querySelector("[data-chosen]")!.textContent).toBe("7 days");
    expect(document.body.textContent).toContain(
      "Anyone with this code can join until 31 December.",
    );

    await press("Make a code");
    expect(asked.at(-2)).toEqual({
      method: "POST",
      path: "/api/rooms/r1/invitations",
      body: { expiresInHours: 168 },
    });
    expect(code()).toMatchObject({
      title: "Wajenzi",
      url: "https://chat.example.org/invite/secret",
      hint: "Anyone with this code can join until 31 December. The code is shown only once. If you need it again, make a new one.",
    });

    // Closed, it is gone, and what is left is the invitation in the list.
    await press("Close the code");
    expect(document.body.innerHTML).not.toContain("invite/secret");
    expect(document.querySelectorAll("li")).toHaveLength(1);
    expect(closed).not.toHaveBeenCalled();
  });

  it.each([
    ["1 day", { expiresInHours: 24 }, "until 25 December."],
    ["30 days", { expiresInHours: 720 }, "until 23 January 2027."],
    ["No end", {}, "until you cancel it."],
  ])("lasts %s where that is chosen", async (choice, body, says) => {
    await open("private");
    await press(choice);
    expect(document.body.textContent).toContain(says);
    await press("Make a code");
    expect(asked.at(-2)!.body).toEqual(body);
    expect(code().hint).toContain(says);
  });

  it("lists who made each and how often it was used, and cancels one once asked", async () => {
    names.learnName("neema@chat.example.org", "Neema Mushi");
    held = [invitation("one"), invitation("gone", { usable: false, revokedAt: "2026-12-02" })];
    await open("private");
    const rows = () => [...document.querySelectorAll("li")].map((each) => each.textContent!);
    expect(rows()[0]).toContain("Made by Neema Mushi");
    expect(rows()[0]).toContain("Times used: 3");
    expect(rows()[1]).toContain("Cancelled");
    expect(rows()[1]).not.toContain("Cancel invitation");

    await press("Cancel invitation");
    expect(document.querySelector("[data-question]")).not.toBeNull();
    expect(asked.some((each) => each.method === "DELETE")).toBe(false);

    refuse = "DELETE";
    await press("Yes");
    expect(document.querySelector("[data-question]")!.textContent).toContain(
      en.invitation.couldNotCancel,
    );
    refuse = null;
    await press("Yes");
    expect(asked.at(-2)).toMatchObject({ method: "DELETE", path: "/api/invitations/one" });
    expect(document.querySelector("[data-question]")).toBeNull();
    expect(rows()[0]).toContain("Cancelled");
  });

  it("says when each ends, with the year where it is another", async () => {
    held = [
      invitation("soon", { expiresAt: "2026-12-31T09:00:00Z" }),
      invitation("later", { expiresAt: "2027-01-04T09:00:00Z" }),
      invitation("open"),
      invitation("over", { usable: false, expiresAt: "2026-12-08T09:00:00Z" }),
    ];
    await open("private");
    const rows = [...document.querySelectorAll("li")].map((each) => each.textContent!);
    expect(rows[0]).toContain("Until 31 December");
    expect(rows[0]).not.toContain("2026");
    expect(rows[1]).toContain("Until 4 January 2027");
    expect(rows[2]).toContain("No end");
    expect(rows[3]).toContain("Ended");
    expect(rows[3]).not.toContain("Until");
    // The day it was made says nothing somebody needs.
    for (const row of rows) expect(row).not.toMatch(/\b1 Dec/);
  });

  it("says that one stopped with its maker, and lets it be cancelled", async () => {
    held = [invitation("stopped", { usable: false, makerStopped: true })];
    await open("public", true);
    const row = document.querySelector("li")!;
    expect(row.textContent).toContain("Not working: Neema Mushi can no longer invite people");
    for (const other of ["Ended", "Cancelled", "No end"])
      expect(row.textContent).not.toContain(other);
    await press("Cancel invitation");
    await press("Yes");
    expect(asked.some((each) => each.method === "DELETE")).toBe(true);
  });

  it("says when a code could not be made, or the list not shown", async () => {
    refuse = "GET";
    await open("private");
    expect(document.querySelector('[role="alert"]')!.textContent).toContain(
      en.invitation.couldNotList,
    );
    refuse = "POST";
    await press("Make a code");
    expect(document.querySelector('[role="alert"]')!.textContent).toContain(
      en.invitation.couldNotMake,
    );
    expect(code()).toBeNull();
  });
});
