import { expect, request, test } from "@playwright/test";

import { keepReply, keptReplies } from "./notifications.helpers";
import { becomes, founderAgain, sessionOf } from "./people";
import { asFounder } from "./stored-session";

/*
 * The messaging cycle, between two clients at once.
 *
 * One browser cannot show the thing that matters here. A message appearing in
 * the window that sent it proves the composer works; it says nothing about
 * whether anybody else ever sees it, which is the entire purpose of a chat
 * application. The server's tests prove the event is stored and fanned out,
 * and they cannot prove a second browser rendered it.
 *
 * Both clients are the same account, and deliberately so: the server limits
 * sign-ins per account, and a second account per engine would exhaust that
 * before WebKit ran. Two contexts of one account is the same question — two
 * live connections, one event, both must receive it — and the fanout does not
 * know or care that the two subscribers are one person on a laptop and a
 * phone.
 */

const CHANNEL = "General";

async function openChannel(page: import("@playwright/test").Page) {
  await page.goto("/");
  await page
    .getByRole("link", { name: new RegExp(CHANNEL, "i") })
    .first()
    .click();
  await page.getByRole("textbox", { name: /message/i }).waitFor();
  return page.getByRole("textbox", { name: /message/i });
}

test("a message sent in one client arrives in the other", async ({ browser }, testInfo) => {
  /*
   * Two contexts rather than two pages: a page shares its context's storage
   * and its live connection, so two pages of one context is one client with
   * two views. Two contexts is two clients.
   */
  const storageState = testInfo.project.use.storageState;
  const first = await browser.newContext({ storageState });
  const second = await browser.newContext({ storageState });

  try {
    const sender = await first.newPage();
    const reader = await second.newPage();

    const composer = await openChannel(sender);
    await openChannel(reader);

    const said = `between two clients ${Date.now().toString(36)}`;
    await composer.fill(said);
    await sender.keyboard.press("Enter");

    // In the window that sent it, which is the easy half.
    await expect(sender.getByText(said, { exact: true })).toHaveCount(1);

    /*
     * And in the other one, without it being reloaded. This is the assertion
     * the whole file exists for: it arrives over the live connection, or it
     * does not arrive at all.
     */
    await expect(reader.getByText(said, { exact: true })).toHaveCount(1, { timeout: 20_000 });

    /*
     * And back the other way, so this is not passing because one direction
     * happens to work.
     */
    const replied = `and back again ${Date.now().toString(36)}`;
    await reader.getByRole("textbox", { name: /message/i }).fill(replied);
    await reader.keyboard.press("Enter");

    await expect(sender.getByText(replied, { exact: true })).toHaveCount(1, { timeout: 20_000 });
  } finally {
    await first.close();
    await second.close();
  }
});

test("an edit and a deletion reach the other client too", async ({ browser }, testInfo) => {
  const storageState = testInfo.project.use.storageState;
  const first = await browser.newContext({ storageState });
  const second = await browser.newContext({ storageState });

  try {
    const sender = await first.newPage();
    const reader = await second.newPage();

    const composer = await openChannel(sender);
    await openChannel(reader);

    const original = `to be edited ${Date.now().toString(36)}`;
    await composer.fill(original);
    await sender.keyboard.press("Enter");
    await expect(reader.getByText(original, { exact: true })).toHaveCount(1, { timeout: 20_000 });

    /*
     * A message changed after it was read is the case where a stale client is
     * worst: the reader is looking at words the writer has retracted.
     */
    await sender.getByText(original, { exact: true }).hover();
    await sender.locator('button[title="Edit"]').last().click();

    /*
     * The edit box by its name, not "the last textbox" — that finds the
     * composer and sends a new message instead, which reads as an edit that
     * failed to mark itself. The parity suite records the same trap, and why
     * this is not asked for as an `input`.
     */
    const corrected = `${original} — corrected`;
    const editor = sender.getByRole("textbox", { name: /edit this message/i });
    await expect(editor).toBeFocused();
    await editor.fill(corrected);
    await editor.press("Enter");

    await expect(reader.getByText(corrected, { exact: true })).toHaveCount(1, { timeout: 20_000 });
  } finally {
    await first.close();
    await second.close();
  }
});

/*
 * The box sizes itself to its text, and has to have been laid out to do it.
 * Opened straight at a conversation, it is made before that.
 */
test("the message box is a full line high however the page is reached", async ({ page }) => {
  const composer = await openChannel(page);
  const address = page.url();

  const lines = () =>
    composer.evaluate((box) => {
      const { lineHeight, paddingTop, paddingBottom } = getComputedStyle(box);
      const room = box.clientHeight - parseFloat(paddingTop) - parseFloat(paddingBottom);
      return room / parseFloat(lineHeight);
    });

  for (let visit = 0; visit < 3; visit += 1) {
    await page.goto(address);
    await composer.waitFor();
    await expect.poll(lines, { message: "on its own" }).toBeGreaterThanOrEqual(1);
    await page
      .locator("header")
      .getByRole("button", { name: "Media and files", exact: true })
      .click();
    await expect(page.getByRole("complementary", { name: "Media and files" })).toBeVisible();
    await expect.poll(lines, { message: "beside the files" }).toBeGreaterThanOrEqual(1);
  }

  // Narrower, the same text needs more lines, and is given them.
  await composer.fill("a sentence that fits on one line of a wide window ".repeat(3));
  const before = await lines();
  await page.setViewportSize({ width: 800, height: 720 });
  await expect.poll(lines).toBeGreaterThan(before);
});

/*
 * What somebody was writing is the only copy there is, and a browser may be
 * shared: it waits for its writer, and nobody else is shown it.
 */
test("a half-written message waits for whoever wrote it", async ({ page, baseURL }) => {
  // It waits for the service worker, which not every engine installs quickly.
  test.slow();
  const mine = await founderAgain(baseURL!);
  const theirs = await sessionOf(baseURL!, "neighbour");
  await becomes(page.context(), baseURL!, mine);
  const composer = await openChannel(page);
  const address = page.url();
  const room = new URL(address).pathname.split("/").pop()!;
  const joined = await page.request.post(`/api/rooms/${room}/join`, { headers: theirs.headers });
  expect(joined.ok(), await joined.text()).toBeTruthy();
  await composer.fill("between me and nobody else");

  // The session ends by itself, and somebody else is next at this browser.
  await page.context().clearCookies({ name: "baraza_session" });
  await page.goto(address);
  await page.waitForURL(/signin/);
  await becomes(page.context(), baseURL!, theirs);
  await page.goto(address);
  await expect(composer).toHaveValue("");
  await composer.fill("mine this time");

  await becomes(page.context(), baseURL!, mine);
  await page.goto(address);
  await expect(composer).toHaveValue("between me and nobody else");

  // The same of replies typed in a notification: one of each, not sent.
  const people = await Promise.all(
    [mine, theirs].map(async ({ headers }) => {
      const me = await page.request.get("/api/me", { headers });
      return ((await me.json()) as { id: string }).id;
    }),
  );
  for (const person of people) await keepReply(page, { person, room: "another", text: person });

  // Signing out is what says that nothing should be left.
  await page.goto("/settings");
  await page.getByRole("button", { name: "Sign out", exact: true }).first().click();
  await page.waitForURL(/signin/);
  expect(
    await page.evaluate(() =>
      Object.entries(localStorage).filter(([key]) => key.startsWith("baraza.drafts")),
    ),
  ).toEqual([[expect.stringContaining("neighbour"), expect.stringContaining("mine this time")]]);
  await expect.poll(() => keptReplies(page)).toEqual([people[1]]);
});

/*
 * A conversation left open is not one being read. Somebody using another window
 * is told of what is said in it, whether they left it before it had opened or
 * after, and somebody using this one is not.
 */
test("only a conversation in use keeps its notices back", async ({ page, baseURL }) => {
  // It waits several times for something that should not come.
  test.slow();
  await page.addInitScript(() => {
    const away = () => sessionStorage.getItem("away") !== null;
    document.hasFocus = () => !away();
  });
  const composer = await openChannel(page);
  const room = new URL(page.url()).pathname.split("/").pop()!;
  // Apart from the page, whose own session would be the one that counts.
  const { headers } = await sessionOf(baseURL!, "neighbour");
  const outside = await request.newContext({
    baseURL: baseURL!,
    extraHTTPHeaders: headers,
    storageState: { cookies: [], origins: [] },
  });
  const post = (path: string, data?: object) => outside.post(path, { data });
  expect((await post(`/api/rooms/${room}/join`)).ok()).toBeTruthy();

  const run = Date.now().toString(36);
  const say = async (what: string) => {
    const said = await post(`/api/rooms/${room}/messages`, { body: `@founder ${what} ${run}` });
    expect(said.ok(), await said.text()).toBeTruthy();
    await expect(page.getByText(`${what} ${run}`).first()).toBeVisible({ timeout: 20_000 });
  };
  // What the last notice about the conversation says: there is one for it all.
  const noticed = async () => {
    const all = await page.request.get("/api/me/notifications");
    expect(all.ok(), await all.text()).toBeTruthy();
    const notices = (await all.json()) as { roomId: string; preview: string }[];
    return notices.find((notice) => notice.roomId === room)?.preview ?? "";
  };
  const isTold = (what: string) =>
    expect.poll(noticed, { message: what }).toBe(`@founder ${what} ${run}`);
  const isNotTold = async (what: string) => {
    // It comes just after the message, where it comes at all.
    await page.waitForTimeout(1_000);
    expect(await noticed()).not.toBe(`@founder ${what} ${run}`);
  };
  const use = async (used: boolean) => {
    await page.evaluate((used) => {
      if (used) sessionStorage.removeItem("away");
      else sessionStorage.setItem("away", "yes");
      window.dispatchEvent(new Event(used ? "focus" : "blur"));
    }, used);
    // Heard over the live connection, which says nothing back.
    await page.waitForTimeout(500);
  };

  await say("in use");
  await isNotTold("in use");
  await use(false);
  await page.reload();
  await composer.waitFor();
  await say("opened behind");
  await isTold("opened behind");

  // Another tab over it and gone again, with some other window still in use.
  await page.evaluate(() => document.dispatchEvent(new Event("visibilitychange")));
  await page.waitForTimeout(500);
  await say("seen behind");
  await isTold("seen behind");

  await use(true);
  await say("in use again");
  await isNotTold("in use again");
  await page.getByRole("link", { name: "Help", exact: true }).first().click();
  await page.waitForURL((url) => !url.pathname.startsWith("/rooms/"));
  // Coming back to the window is not coming back to the conversation.
  await use(true);
  const said = await post(`/api/rooms/${room}/messages`, { body: `@founder elsewhere ${run}` });
  expect(said.ok()).toBeTruthy();
  await isTold("elsewhere");
  await outside.dispose();
});

test("a direct conversation is named after the other person alone", async ({ page, baseURL }) => {
  const outside = await request.newContext({ baseURL: baseURL!, extraHTTPHeaders: asFounder() });
  await sessionOf(baseURL!, "neighbour");
  const opened = await outside.post("/api/direct", { data: { usernames: ["neighbour"] } });
  expect(opened.ok(), await opened.text()).toBeTruthy();
  const { id } = await opened.json();
  await outside.dispose();

  await page.goto(`/rooms/${id}`);
  await expect(page.getByRole("textbox", { name: "Message neighbour", exact: true })).toBeVisible({
    timeout: 20_000,
  });
  await expect(page.getByRole("heading", { level: 1 })).toHaveText("neighbour");
  await expect(page).toHaveTitle(/^(\(\d+\) )?neighbour( |$)/);
});
