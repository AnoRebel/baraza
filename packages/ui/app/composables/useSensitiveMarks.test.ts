// @vitest-environment jsdom
import type { Attachment, Message } from "@baraza/types";
import { beforeEach, describe, expect, it, vi } from "vitest";
import { reactive, ref } from "vue";

import { useLastSeen } from "./useLastSeen";

vi.stubGlobal("ref", ref);
vi.stubGlobal("reactive", reactive);
vi.stubGlobal("useLastSeen", useLastSeen);
vi.stubGlobal("useServerInfo", () => ({ obscureSensitiveMedia: ref(true) }));
vi.stubGlobal("useMediaLoading", () => ({ allow: () => {} }));
vi.stubGlobal("useMediaUrl", () => (url: string) => url);

const { useSensitiveMarks } = await import("./useSensitiveMarks");
vi.stubGlobal("useSensitiveMarks", useSensitiveMarks);
const { usePreviewSource, useSensitiveMedia } = await import("./useSensitiveMedia");

const photo = (id: string, sensitive = false) =>
  ({ id, sensitive, previewUrl: `/${id}/preview` }) as Attachment;
const marked = (attachmentId: string, sensitive: boolean) => ({
  eventId: "$a",
  attachmentId,
  sensitive,
  sensitiveSource: sensitive ? ("moderator" as const) : undefined,
});

beforeEach(() => localStorage.clear());

describe("a file marked while a page is open", () => {
  it("is covered whatever the message it was read with says", () => {
    const { covered } = useSensitiveMedia();
    expect(covered(photo("one"))).toBe(false);

    useSensitiveMarks().note(marked("one", true));
    expect(covered(photo("one"))).toBe(true);
    expect(usePreviewSource()(photo("one"), true)).toBe("/one/preview?cover=1");
    expect(covered(photo("another"))).toBe(false);
  });

  it("is shown again once the mark is taken off", () => {
    const { note } = useSensitiveMarks();
    note(marked("two", true));
    note(marked("two", false));
    expect(useSensitiveMedia().covered(photo("two", true))).toBe(false);
  });

  it("goes back to being covered when nobody would tell us it was marked again", () => {
    const { note, doubt } = useSensitiveMarks();
    note(marked("three", false));
    note(marked("four", true));
    doubt();
    expect(useSensitiveMedia().covered(photo("three", true))).toBe(true);
    expect(useSensitiveMedia().covered(photo("four"))).toBe(true);
  });

  it("is covered in what is kept to read with no connection", () => {
    const seen = useLastSeen();
    const message = { id: "$a", attachments: [photo("five"), photo("six")] } as Message;
    seen.keep("room", [message]);

    useSensitiveMarks().note(marked("five", true));

    expect(seen.of("room")!.messages[0]!.attachments).toEqual([
      { ...photo("five", true), sensitiveSource: "moderator" },
      photo("six"),
    ]);
  });
});
