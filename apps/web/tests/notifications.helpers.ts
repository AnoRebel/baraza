import type { Page } from "@playwright/test";

/*
 * Replies typed in a notification, where the service worker keeps them until
 * they have arrived. No browser here shows a notification to type one in.
 */

interface Reply {
  person: string;
  room: string;
  thread?: string;
  text: string;
  state?: "sending" | "failed" | "unsure";
}

/** Keeps one as the worker does before sending it, once there is a worker. */
export const keepReply = (page: Page, reply: Reply) =>
  page.evaluate(async (reply) => {
    await navigator.serviceWorker.ready;
    const token = crypto.randomUUID();
    const cache = await caches.open("baraza-replies");
    await cache.put(
      `/kept-reply/${token}`,
      Response.json({ state: "failed", at: Date.now(), ...reply, token }),
    );
  }, reply);

/** What is still kept, by its words. */
export const keptReplies = (page: Page) =>
  page.evaluate(async () => {
    const cache = await caches.open("baraza-replies");
    const all = await Promise.all(
      (await cache.keys()).map(async (at) => (await cache.match(at))!.json()),
    );
    return all.map((reply: { text: string }) => reply.text);
  });
