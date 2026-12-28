// @vitest-environment jsdom
import { beforeEach, describe, expect, it, vi } from "vitest";
import { nextTick, ref, watch } from "vue";

import { useDrafts } from "./useDraft";

const user = ref<{ address: string } | null>(null);
vi.stubGlobal("useAuth", () => ({ user }));

/*
 * Words that come back to a message box: a reply typed in a notification that
 * could not be sent.
 */
beforeEach(() => {
  localStorage.clear();
  user.value = { address: "@amina@hapa.example" };
});

describe("whose it is", () => {
  it("is shown to nobody else, and is there when its writer is back", () => {
    useDrafts().keep("room", "between me and Neema");
    user.value = { address: "@juma@hapa.example" };
    expect(useDrafts().of("room")).toBe("");
    useDrafts().keep("room", "Juma here");
    user.value = { address: "@amina@hapa.example" };
    expect(useDrafts().of("room")).toBe("between me and Neema");
  });

  it("is nobody's while nobody is signed in", () => {
    useDrafts().keep("room", "between me and Neema");
    user.value = null;
    expect(useDrafts().of("room")).toBe("");
    useDrafts().keep("room", "whose is this?");
    user.value = { address: "@amina@hapa.example" };
    expect(useDrafts().of("room")).toBe("between me and Neema");
  });
});

describe("adding to what is being written", () => {
  it("is the whole of it where nothing was", () => {
    useDrafts().add("room", "on my way");
    expect(useDrafts().of("room")).toBe("on my way");
  });

  it("goes on a new line after what was", () => {
    useDrafts().keep("room/thread/$root", "about the hall");
    useDrafts().add("room/thread/$root", "on my way");
    expect(useDrafts().of("room/thread/$root")).toBe("about the hall\non my way");
    expect(useDrafts().of("room")).toBe("");
  });

  it("is heard of by a message box already on the page", async () => {
    let heard = 0;
    const stop = watch(useDrafts().added, () => heard++);
    useDrafts().add("room", "on my way");
    await nextTick();
    useDrafts().keep("room", "what is typed there says so itself");
    await nextTick();
    stop();
    expect(heard).toBe(1);
  });
});
