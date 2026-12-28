// @vitest-environment jsdom
import { beforeEach, describe, expect, it } from "vitest";
import { nextTick, watch } from "vue";

import { useDrafts } from "./useDraft";

/*
 * Words that come back to a message box: a reply typed in a notification that
 * could not be sent.
 */
beforeEach(() => localStorage.clear());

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
