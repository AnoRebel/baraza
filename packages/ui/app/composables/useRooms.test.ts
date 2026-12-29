import { expect, it, vi } from "vitest";

/*
 * What a page writes into a conversation is from the person it shows, even once
 * somebody else has signed in there in another tab: the server refuses it then.
 */
const written = new Map<string, unknown>();
const write = async (path: string, body?: unknown) => void written.set(path, body);
vi.stubGlobal("useApi", () => ({ post: write, put: write }));
vi.stubGlobal("useAuth", () => ({ user: { value: { id: "amina" } } }));

const { useRooms } = await import("./useRooms");

it("names whose it is in everything it posts", async () => {
  const rooms = useRooms();
  await rooms.send("room", "hello", "t");
  await rooms.sendRemote("room", "hello");
  await rooms.reply("room", "root", "hello", "t");
  await rooms.schedule("room", "hello", new Date());
  await rooms.forward("room", "said", "elsewhere");
  await rooms.pressAction("room", "said", "yes", { version: 2 });
  await rooms.pressAction("room", "said", "no");
  expect(written.size).toBe(7);
  for (const [path, body] of written) expect(body, path).toMatchObject({ from: "amina" });
});
