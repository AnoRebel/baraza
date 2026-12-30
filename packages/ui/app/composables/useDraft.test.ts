// @vitest-environment jsdom
import { beforeEach, describe, expect, it, vi } from "vitest";
import { ref, watch } from "vue";

import { draftsKey, dropDrafts } from "#layers/ui/app/lib/drafts-key";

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

describe("where the device has no room for more", () => {
  it("is still there for its writer, and is said not to be stored", () => {
    const full = vi.spyOn(Storage.prototype, "setItem").mockImplementation(() => {
      throw new Error("full");
    });
    expect(useDrafts().add("room", "on my way")).toBe(false);
    expect(useDrafts().of("room")).toBe("on my way");
    user.value = { address: "@juma@hapa.example" };
    expect(useDrafts().of("room")).toBe("");
    full.mockRestore();

    user.value = { address: "@amina@hapa.example" };
    expect(useDrafts().add("room", "nearly there")).toBe(true);
    expect(useDrafts().of("room")).toBe("on my way\nnearly there");
  });
});

describe("the token of words sent before", () => {
  it("goes with them for as long as they are unchanged", () => {
    const drafts = useDrafts();
    drafts.add("room", "on my way", "t1");
    expect(drafts.tokenOf("room")).toBe("t1");
    drafts.keep("room", "on my way");
    expect(drafts.tokenOf("room")).toBe("t1");
    drafts.keep("room", "");
    drafts.keep("room", "on my way");
    expect(drafts.tokenOf("room")).toBeUndefined();
  });

  it("does not go with words added to others", () => {
    const drafts = useDrafts();
    drafts.keep("room", "about the hall");
    drafts.add("room", "on my way", "t1");
    expect(drafts.tokenOf("room")).toBeUndefined();
  });
});

describe("words that come back from being sent", () => {
  it("go before what was written since, for whoever wrote them", () => {
    const back = useDrafts().take("room", "first", "t1");
    useDrafts().add("room", "second");
    user.value = { address: "@juma@hapa.example" };
    back();
    expect(useDrafts().of("room")).toBe("");
    user.value = { address: "@amina@hapa.example" };
    expect(useDrafts().of("room")).toBe("first\nsecond");
  });

  it("come back after the session has ended by itself", () => {
    const back = useDrafts().take("room", "first");
    user.value = null;
    back();
    user.value = { address: "@amina@hapa.example" };
    expect(useDrafts().of("room")).toBe("first");
  });

  it("do not come back to somebody who has signed out, or in again since", () => {
    const back = [useDrafts().take("room", "first", "t1"), useDrafts().take("room", "second")];
    user.value = null;
    dropDrafts(draftsKey("@amina@hapa.example"));
    back[0]!();
    user.value = { address: "@amina@hapa.example" };
    back[1]!();
    expect(useDrafts().of("room")).toBe("");
    useDrafts().take("room", "third")();
    expect(useDrafts().of("room")).toBe("third");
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

  it("is heard of by the message box it is for, and only where that is on the page", () => {
    const heard: string[] = [];
    const stop = watch(useDrafts().added, ({ key }) => heard.push(key), { flush: "sync" });
    useDrafts().add("room", "on my way");
    useDrafts().add("room", "nearly there");
    const back = useDrafts().take("room/thread/$root", "to the thread");
    useDrafts().keep("room", "what is typed there says so itself");
    back();
    const late = useDrafts().take("room", "Amina's");
    user.value = { address: "@juma@hapa.example" };
    late();
    stop();
    expect(heard).toEqual(["room", "room", "room/thread/$root"]);
  });
});
