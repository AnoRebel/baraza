import type { SharedFile } from "@baraza/types";
import { ApiError } from "@baraza/types";
import { beforeEach, describe, expect, it, vi } from "vitest";
import { nextTick, reactive, ref, watch } from "vue";

/*
 * Reading a list of files a page at a time.
 *
 * Against a stand-in for the server that pages as the real one does, so what
 * is checked is which files end up in the list when it changes meanwhile, or
 * an answer comes late.
 */

const pageSize = 3;

/** What each path holds, newest first. */
let shared: Record<string, SharedFile[]>;
let requests: string[];
let gate: Promise<void> | null;
let refusal: Error | null;

function file(id: string, kind: SharedFile["kind"] = "image", eventId = `$${id}`): SharedFile {
  return { id, kind, eventId } as SharedFile;
}

const photos = (...ids: string[]) => ids.map((id) => file(id));

/** What the page has heard was deleted. */
const removed = reactive(new Map<string, string>());
vi.stubGlobal("useRemovedFiles", () => ({ groups: removed }));
vi.stubGlobal("ref", ref);
vi.stubGlobal("watch", watch);
vi.stubGlobal("useApi", () => ({
  async get(url: string) {
    requests.push(url);
    // Read before waiting, as an answer already on its way is.
    const refused = refusal;
    const { pathname, searchParams } = new URL(url, "http://baraza.example");
    const [, path, one] = pathname.split("/");
    if (one) {
      const found = shared[`/${path}`]!.find(({ id }) => id === one);
      if (refused || !found)
        throw refused ?? new ApiError({ code: "not-found", message: "no" }, 404);
      return found;
    }
    const all = shared[pathname]!.filter(
      ({ kind }) => searchParams.get("type") !== "photos" || kind === "image",
    );
    // The last file read rather than a count, as the real cursor is.
    const after = searchParams.get("after");
    const from = after ? all.findIndex(({ id }) => id === after) + 1 : 0;
    const files = all.slice(from, from + pageSize);
    const next = from + pageSize < all.length ? files.at(-1)!.id : "";
    await gate;
    if (refused) throw refused;
    return { files, next };
  },
}));

const { useFiles } = await import("./useFiles");

/** Holds every answer back until it is let go. */
function holdAnswers(): () => void {
  let release = () => {};
  gate = new Promise((resolve) => {
    release = () => {
      gate = null;
      resolve();
    };
  });
  return () => release();
}

const settled = () => new Promise((resolve) => setTimeout(resolve));
const ids = (list: ReturnType<typeof useFiles>) => list.files.value.map(({ id }) => id);

beforeEach(() => {
  shared = {
    "/a": photos("a7", "a6", "a5", "a4", "a3", "a2", "a1"),
    "/b": [file("b1", "pdf")],
  };
  removed.clear();
  requests = [];
  gate = null;
  refusal = null;
});

describe("a list of files", () => {
  it("reads on to the end, and then asks for nothing more", async () => {
    const list = useFiles(ref("/a"));
    expect(list.loading.value).toBe(true);
    await settled();
    expect(ids(list)).toEqual(["a7", "a6", "a5"]);
    expect(list.done.value).toBe(false);

    await list.more();
    await list.more();
    expect(ids(list)).toEqual(["a7", "a6", "a5", "a4", "a3", "a2", "a1"]);
    expect(list.done.value).toBe(true);

    await list.more();
    expect(requests).toHaveLength(3);
  });

  it("asks for one page at a time", async () => {
    const list = useFiles(ref("/a"));
    await settled();
    await Promise.all([list.more(), list.more()]);
    expect(ids(list)).toEqual(["a7", "a6", "a5", "a4", "a3", "a2"]);
  });

  it("drops a late page of another type", async () => {
    shared["/a"] = [file("d1", "pdf"), ...shared["/a"]!];
    const list = useFiles(ref("/a"));
    await settled();
    const release = holdAnswers();
    const late = list.more();
    list.group.value = "photos";
    expect(ids(list), "the other type's files are still shown").toEqual([]);
    release();
    await late;
    await settled();
    expect(ids(list)).toEqual(["a7", "a6", "a5"]);
    expect(requests.at(-1)).toContain("type=photos");
    expect(list.loading.value).toBe(false);
  });

  it("drops a late page of another conversation", async () => {
    const path = ref("/a");
    const list = useFiles(path);
    await settled();
    const release = holdAnswers();
    const late = list.more();
    path.value = "/b";
    release();
    await late;
    await settled();
    expect(ids(list)).toEqual(["b1"]);
    expect(list.done.value).toBe(true);
  });

  it("says what went wrong, keeps what it had, and goes on from there", async () => {
    const list = useFiles(ref("/a"));
    await settled();
    refusal = new ApiError({ code: "internal", message: "the disk is full" }, 500);
    await list.more();
    expect(list.failure.value).toBe("the disk is full");
    expect(list.refused.value).toBe(false);
    expect(ids(list)).toEqual(["a7", "a6", "a5"]);

    refusal = null;
    await list.refresh();
    expect(list.failure.value).toBeNull();
    await list.more();
    expect(ids(list)).toEqual(["a7", "a6", "a5", "a4", "a3", "a2"]);
  });

  it.each([
    ["forbidden", 403],
    ["not-found", 404],
  ] as const)("shows nothing once the reader is refused (%s)", async (code, status) => {
    const list = useFiles(ref("/a"));
    await settled();
    refusal = new ApiError({ code, message: "no" }, status);
    await list.more();
    expect(list.refused.value).toBe(true);
    expect(ids(list)).toEqual([]);
  });

  it("puts a new file first and keeps what was read below it", async () => {
    const list = useFiles(ref("/a"));
    await settled();
    await list.more();
    shared["/a"] = [file("a8"), ...shared["/a"]!];
    await list.refresh();
    expect(ids(list)).toEqual(["a8", "a7", "a6", "a5", "a4", "a3", "a2"]);
    await list.more();
    expect(ids(list)).toEqual(["a8", "a7", "a6", "a5", "a4", "a3", "a2", "a1"]);
  });

  it("starts over when too much is new to join to what was read", async () => {
    const list = useFiles(ref("/a"));
    await settled();
    await list.more();
    shared["/a"] = [...photos("n4", "n3", "n2", "n1"), ...shared["/a"]!];
    await list.refresh();
    expect(ids(list)).toEqual(["n4", "n3", "n2"]);
    await list.more();
    expect(ids(list)).toEqual(["n4", "n3", "n2", "n1", "a7", "a6"]);
  });

  it("does not keep files that have gone from the end", async () => {
    shared["/a"] = photos("a4", "a3", "a2", "a1");
    const list = useFiles(ref("/a"));
    await settled();
    await list.more();
    shared["/a"] = photos("a4", "a3");
    await list.refresh();
    expect(ids(list)).toEqual(["a4", "a3"]);
    expect(list.done.value).toBe(true);
  });

  it("reads as far as it had again, without emptying meanwhile", async () => {
    const list = useFiles(ref("/a"));
    await settled();
    await list.more();
    shared["/a"] = shared["/a"]!.filter(({ id }) => id !== "a6").map((one) =>
      one.id === "a3" ? { ...one, sensitive: true } : one,
    );
    const release = holdAnswers();
    const reading = list.reread();
    expect(ids(list)).toEqual(["a7", "a6", "a5", "a4", "a3", "a2"]);
    release();
    await reading;
    expect(ids(list)).toEqual(["a7", "a5", "a4", "a3", "a2", "a1"]);
    expect(list.files.value.find(({ id }) => id === "a3")?.sensitive).toBe(true);
    expect(list.done.value).toBe(true);
  });

  it("says a file is there, and takes what the server now says of it", async () => {
    const list = useFiles(ref("/a"));
    await settled();
    shared["/a"] = shared["/a"]!.map((one) =>
      one.id === "a6" ? { ...one, sensitive: true } : one,
    );
    expect(await list.has(list.files.value[1]!)).toBe(true);
    expect(requests.at(-1)).toBe("/a/a6");
    expect(list.files.value[1]!.sensitive).toBe(true);
    expect(list.loading.value).toBe(false);
  });

  it.each([
    ["forbidden", 403, false],
    ["not-found", 404, false],
    ["unauthenticated", 401, undefined],
    ["rate-limited", 429, undefined],
    ["internal", 500, undefined],
  ] as const)("takes only a refusal for a file having gone (%s)", async (code, status, there) => {
    const list = useFiles(ref("/a"));
    await settled();
    refusal = new ApiError({ code, message: "no" }, status);
    expect(await list.has(list.files.value[0]!)).toBe(there);
    refusal = new TypeError("no network");
    expect(await list.has(list.files.value[0]!)).toBeUndefined();
    expect(ids(list)).toEqual(["a7", "a6", "a5"]);
  });

  it("leaves out a message's files once it has gone, even from an answer on its way", async () => {
    // Two files on one message, on either side of the end of a page.
    shared["/a"] = [...photos("a7", "a6"), file("a5", "image", "$gone")];
    shared["/a"].push(file("a4", "image", "$gone"), ...photos("a3"));
    const list = useFiles(ref("/a"));
    await settled();
    const release = holdAnswers();
    const page = list.more();
    list.forget("$gone");
    expect(ids(list)).toEqual(["a7", "a6"]);
    release();
    await page;
    expect(ids(list)).toEqual(["a7", "a6", "a3"]);
  });

  it("leaves out a file deleted anywhere, even when asked for all of it again", async () => {
    const list = useFiles(ref("/a"));
    await settled();
    const release = holdAnswers();
    const page = list.more();
    removed.set("a6", "photos");
    removed.set("a4", "photos");
    await nextTick();
    expect(ids(list)).toEqual(["a7", "a5"]);
    release();
    await page;
    await list.reread();
    expect(ids(list)).not.toContain("a6");
    expect(ids(list)).not.toContain("a4");
  });

  it("starts over in another order, and keeps what came with the files", async () => {
    const sort = ref("size");
    const list = useFiles(ref("/a"), sort);
    await settled();
    await list.more();
    expect(requests.every((url) => url.includes("sort=size"))).toBe(true);
    expect(list.latest.value?.next).toBe("a2");
    sort.value = "newest";
    expect(ids(list)).toEqual([]);
    await settled();
    expect(requests.at(-1)).toContain("sort=newest");
    expect(requests.at(-1)).not.toContain("after=");
    expect(ids(list)).toEqual(["a7", "a6", "a5"]);
  });
});
