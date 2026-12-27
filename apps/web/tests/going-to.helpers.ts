import type { Page } from "@playwright/test";

/**
 * Opens a conversation at one of its messages, as a link to it does, and waits
 * for the answer that says where it is.
 *
 * The conversation opens at its latest first, and asks for the message after
 * that. Drawing the first can take a slow computer longer than a check waits
 * for something to be on screen, so that wait starts from here.
 *
 * For a message that is not among the latest, or is a reply, or is gone: one
 * that is there already is not asked for.
 */
export async function goToMessage(page: Page, room: string, message: string) {
  const answered = page.waitForResponse((response) => {
    const url = new URL(response.url());
    if (response.request().method() !== "GET") return false;
    // The page around it, or the thread it is a reply in. Its own thread is
    // asked for before either, to learn which.
    if (url.searchParams.has("around")) return true;
    const thread = /\/threads\/([^/]+)$/.exec(url.pathname)?.[1];
    return thread !== undefined && decodeURIComponent(thread) !== message;
  });
  await page.goto(`/rooms/${room}?at=${encodeURIComponent(message)}`);
  await answered;
}
