// @vitest-environment jsdom
import type { Message } from "@baraza/types";
import { beforeEach, describe, expect, it, vi } from "vitest";
import { reactive } from "vue";

import { useLastSeen } from "./useLastSeen";

vi.stubGlobal("reactive", reactive);
vi.stubGlobal("useLastSeen", useLastSeen);

const { useRemovedFiles } = await import("./useRemovedFiles");

const message = (id: string, ...files: string[]) =>
  ({ id, attachments: files.map((file) => ({ id: file })) }) as Message;

beforeEach(() => localStorage.clear());

describe("a file that was deleted", () => {
  it("is known everywhere, and announced to the page once", () => {
    const heard: string[] = [];
    const hear = (event: Event) => heard.push((event as CustomEvent<string>).detail);
    window.addEventListener("baraza:file-removed", hear);

    const { note, groups } = useRemovedFiles();
    // By whoever deleted it, and again when the server tells everybody.
    note({ eventId: "$a", attachmentId: "one", group: "photos" });
    note({ eventId: "$a", attachmentId: "one", group: "photos" });

    expect(groups.get("one")).toBe("photos");
    expect(heard).toEqual(["one"]);
    window.removeEventListener("baraza:file-removed", hear);
  });

  it("leaves what is kept to read with no connection", () => {
    const seen = useLastSeen<Message>();
    seen.keep("room", [message("$a", "two", "three"), message("$b", "four")]);

    useRemovedFiles().note({ eventId: "$a", attachmentId: "two", group: "videos" });

    const [first, second] = seen.of("room")!.messages;
    expect(first).toMatchObject({ attachments: [{ id: "three" }], removedFiles: ["videos"] });
    expect(second).toEqual(message("$b", "four"));
  });
});
