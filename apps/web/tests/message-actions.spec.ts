import {
  type APIRequestContext,
  expect,
  type Locator,
  type Page,
  request as playwrightRequest,
  test,
} from "@playwright/test";

import { png } from "./media.helpers";

/*
 * Answering a question from the keyboard alone.
 *
 * The accessibility pass says axe finds nothing wrong with the markup. This
 * asks the other question: whether somebody who cannot use a mouse can
 * actually reach a button, press it, and be told what happened. Those are
 * three separate things and axe checks none of them.
 */

/*
 * A channel of this file's own, made once per run.
 *
 * Not "General". Every other spec reads that channel, and a fixture posting
 * messages with buttons into it changes what they find — tab order, message
 * counts, which control is nth. Two keyboard tests and a messaging test failed
 * that way before this: each passed alone and failed in the suite, which is
 * the shape of a test that pollutes rather than one that is wrong.
 */
const CHANNEL = `choices-${Date.now().toString(36)}`;

/** Signs in as the founder and returns an authorised header. */
async function asFounder(request: import("@playwright/test").APIRequestContext) {
  const signIn = await request.post("/api/auth/signin", {
    data: { username: "founder", password: "correct horse battery staple" },
  });
  expect(signIn.ok(), "could not sign in to post the fixture").toBeTruthy();
  return { Authorization: `Bearer ${(await signIn.json()).token}` };
}

/** The channel these tests use, created on first call. */
async function ourChannel(
  request: import("@playwright/test").APIRequestContext,
  authorised: Record<string, string>,
) {
  const rooms = await request.get("/api/rooms", { headers: authorised });
  const existing = (await rooms.json()).find((room: { slug?: string }) => room.slug === CHANNEL);
  if (existing) return existing;

  const created = await request.post("/api/rooms", {
    headers: authorised,
    data: { slug: CHANNEL, name: CHANNEL, topic: "Messages that ask something" },
  });
  expect(created.ok(), "the fixture channel could not be created").toBeTruthy();
  return created.json();
}

/** Posts a message carrying buttons, as a program would. */
async function offerAChoice(
  request: import("@playwright/test").APIRequestContext,
  baseURL: string,
  body: string,
) {
  const authorised = await asFounder(request);
  const room = await ourChannel(request, authorised);

  const posted = await request.post(`/api/rooms/${room.id}/messages`, {
    headers: authorised,
    data: {
      body,
      actions: [
        { name: "yes", label: "Yes" },
        { name: "no", label: "No" },
      ],
    },
  });
  expect(posted.ok(), "the fixture message was refused").toBeTruthy();
  void baseURL;
}

test("a choice can be answered from the keyboard", async ({ page, request, baseURL }) => {
  const body = `Keyboard choice ${Date.now().toString(36)}`;
  await offerAChoice(request, baseURL!, body);

  await page.goto("/");
  await page
    .getByRole("link", { name: new RegExp(CHANNEL, "i") })
    .first()
    .click();
  await page.getByRole("textbox", { name: /message/i }).waitFor();

  // Found by role, which is how a screen reader looks: a div with a click
  // handler would not be here.
  const yes = page.getByRole("button", { name: "Yes" }).last();
  await expect(yes).toBeVisible();

  /*
   * Focused directly rather than tabbed to from the top of the page. Tab order
   * through a whole conversation is a different assertion — and a fragile one,
   * since it changes with every message — while what matters here is that the
   * control takes focus at all and answers the keyboard when it has it.
   */
  await yes.focus();
  await expect(yes).toBeFocused();

  await page.keyboard.press("Enter");

  /*
   * The outcome, said rather than only shown.
   *
   * In a live region, so somebody who cannot see the row change is told. The
   * text is the translated one, which is also a check that the row does not
   * hard-code English.
   */
  await expect(
    page
      .getByRole("status")
      .filter({ hasText: /answered/i })
      .first(),
  ).toBeAttached({
    timeout: 15_000,
  });
});

test("a message offering nothing has no buttons to reach", async ({ page, request, baseURL }) => {
  /*
   * The counterpart. Without it, a row that rendered buttons on every message
   * would pass the test above while putting controls on messages that offer
   * none.
   */
  const authorised = await asFounder(request);
  const room = await ourChannel(request, authorised);

  const body = `No choices here ${Date.now().toString(36)}`;
  await request.post(`/api/rooms/${room.id}/messages`, {
    headers: authorised,
    data: { body },
  });
  void baseURL;

  await page.goto("/");
  await page
    .getByRole("link", { name: new RegExp(CHANNEL, "i") })
    .first()
    .click();
  await page.getByText(body, { exact: true }).waitFor();

  /*
   * Scoped to this message's own bubble rather than to the page.
   *
   * The channel still holds the message from the test above, which does offer
   * buttons — asserting none exist anywhere would fail for the wrong reason
   * and would keep failing as the channel filled up.
   */
  const bubble = page.locator("li, article, div").filter({ hasText: body }).last();
  await expect(bubble).toBeVisible();
  await expect(bubble.getByRole("button", { name: "Yes" })).toHaveCount(0);
  await expect(bubble.getByRole("button", { name: "No" })).toHaveCount(0);
});

test("one file is deleted from its message, by keyboard", async ({ page, request }) => {
  const authorised = await asFounder(request);
  const room = await ourChannel(request, authorised);
  const body = `Two photos ${Date.now().toString(36)}`;
  const attachmentIds: string[] = [];
  for (const [name, colour] of [
    ["stage.png", [90, 40, 20]],
    ["crowd.png", [20, 40, 90]],
  ] as const) {
    const uploaded = await request.post(`/api/rooms/${room.id}/attachments`, {
      headers: authorised,
      multipart: { file: { name, mimeType: "image/png", buffer: png([...colour]) } },
    });
    attachmentIds.push((await uploaded.json()).id);
  }
  const posted = await request.post(`/api/rooms/${room.id}/messages`, {
    headers: authorised,
    data: { body, attachmentIds },
  });
  expect(posted.ok(), "the fixture message was refused").toBeTruthy();

  await page.goto(`/rooms/${room.id}`);
  const message = page.locator("[data-message-id]").filter({ hasText: body });
  const question = page.getByRole("dialog", { name: "Delete this photo?" });
  const removed = message.getByText("Photo removed");

  // From the message's menu, where each is named.
  await message.getByText(body).click({ button: "right" });
  await expect(page.getByRole("menuitem", { name: "Delete crowd.png" })).toBeVisible();
  const stage = page.getByRole("menuitem", { name: "Delete stage.png" });
  // Nor could the whole message be meant for one of them.
  await expect(page.getByRole("menuitem", { name: "Delete message", exact: true })).toBeVisible();
  // The menu has the keyboard, and says which of its items is meant.
  const meant = page.getByRole("menu");
  const id = await stage.getAttribute("id");
  for (let n = 0; n < 20; n += 1) {
    if ((await meant.getAttribute("aria-activedescendant")) === id) break;
    await page.keyboard.press("ArrowDown");
  }
  await expect(meant).toHaveAttribute("aria-activedescendant", id!);
  await page.keyboard.press("Enter");
  await expect(question).toContainText("stage.png");
  await question.getByRole("button", { name: "Delete" }).press("Enter");
  await expect(removed).toHaveCount(1);
  // Wherever the keyboard was before the menu, and not at the top of the page.
  await expect(page.locator("body")).not.toBeFocused();
  await expect(message.getByRole("button", { name: "stage.png" })).toHaveCount(0);

  // And from the photo itself.
  await message.getByRole("button", { name: "crowd.png" }).press("Enter");
  await page.getByRole("dialog").getByRole("button", { name: "Delete photo" }).press("Enter");
  await question.getByRole("button", { name: "Delete" }).press("Enter");
  await expect(removed).toHaveCount(2);
  // The photo it was opened from has gone, so what took its place has it.
  await expect(removed.last()).toBeFocused();
  await expect(page.getByRole("dialog")).toHaveCount(0);
  await expect(message.getByText(body)).toBeVisible();
});

/*
 * What becomes of a message's replies when it is deleted.
 *
 * The founder moderates everywhere, and is who the stored session is signed in
 * as, so asking as them needs no headers. The author holds what any member
 * does, and reads with a session of their own.
 */
test.describe("deleting a message that has replies", () => {
  const password = "correct horse battery staple";
  type Headers = Record<string, string>;
  const moderator: Headers = {};
  let author: Headers;
  let authorState: Awaited<ReturnType<APIRequestContext["storageState"]>>;
  let room: { id: string };

  test.beforeAll(async ({ baseURL, request }) => {
    const theirs = await playwrightRequest.newContext({
      baseURL: baseURL!,
      storageState: { cookies: [], origins: [] },
    });
    const username = "replier";
    const signIn = () => theirs.post("/api/auth/signin", { data: { username, password } });
    let signedIn = await signIn();
    if (!signedIn.ok()) {
      await theirs.post("/api/auth/register", { data: { username, password } });
      signedIn = await signIn();
    }
    expect(signedIn.ok(), "the author could not sign in").toBeTruthy();
    author = { Authorization: `Bearer ${(await signedIn.json()).token}` };
    // A first visit is offered the tour, which would cover the conversation.
    await theirs.put("/api/me/preferences/tours", {
      headers: author,
      data: { seen: ["chat"], reached: {} },
    });
    authorState = await theirs.storageState();

    room = await ourChannel(request, moderator);
    await theirs.post(`/api/rooms/${room.id}/join`, { headers: author, data: {} });
    await theirs.dispose();
  });

  async function say(request: APIRequestContext, headers: Headers, body: string, root?: string) {
    const path = root ? `threads/${encodeURIComponent(root)}/replies` : "messages";
    const sent = await request.post(`/api/rooms/${room.id}/${path}`, { headers, data: { body } });
    expect(sent.ok(), `"${body}" was refused`).toBeTruthy();
    return (await sent.json()).id as string;
  }

  /** A message and as many replies, all by the other person. */
  async function thread(request: APIRequestContext, by: Headers, replies: number) {
    const body = `Thread ${Date.now().toString(36)}`;
    const root = await say(request, by, body);
    const answers: string[] = [];
    for (let n = 1; n <= replies; n += 1) {
      answers.push(
        await say(request, by === author ? moderator : author, `${body} reply ${n}`, root),
      );
    }
    return { body, root, answers };
  }

  async function ask(page: Page, root: string) {
    await page.goto(`/rooms/${room.id}`);
    const message = page.locator(`[id="message-${root}"]`);
    await message.getByRole("button", { name: "Delete message", exact: true }).press("Enter");
    const question = page.getByRole("dialog", { name: "Delete this message?" });
    await expect(question.getByRole("button", { name: "Cancel" })).toBeFocused();
    return { message, question };
  }

  /** Opens a message's menu with the keys for it, from a button of its own. */
  async function menuOf(page: Page, message: Locator) {
    await message.getByRole("button").first().focus();
    await page.keyboard.press("Shift+F10");
    const menu = page.getByRole("menu");
    await expect(menu.getByRole("menuitem", { name: "Copy text" })).toBeVisible();
    return menu;
  }

  /** Chooses "Delete message" with the arrow keys. */
  async function askFromMenu(page: Page, message: Locator) {
    const menu = await menuOf(page, message);
    const item = menu.getByRole("menuitem", { name: "Delete message", exact: true });
    await expect(item).toBeVisible();
    const id = await item.getAttribute("id");
    for (let n = 0; n < 20; n += 1) {
      if ((await menu.getAttribute("aria-activedescendant")) === id) break;
      await page.keyboard.press("ArrowDown");
    }
    await expect(menu).toHaveAttribute("aria-activedescendant", id!);
    await page.keyboard.press("Enter");
    const question = page.getByRole("dialog", { name: "Delete this message?" });
    await expect(question.getByRole("button", { name: "Cancel" })).toBeFocused();
    return question;
  }

  test("its author is told they stay, and they do", async ({ browser, request }) => {
    const { root, answers } = await thread(request, author, 2);
    const page = await browser.newPage({ storageState: authorState });
    const { message, question } = await ask(page, root);

    await expect(question).toContainText("Its 2 replies will stay.");
    await expect(question.getByRole("checkbox")).toHaveCount(0);
    await question.getByRole("button", { name: "Cancel" }).press("Enter");

    // One fewer, counted as the button under the message counts.
    await request.delete(`/api/rooms/${room.id}/messages/${answers[0]}`, { headers: moderator });
    const replies = message.getByRole("button", { name: /\d repl/ });
    await expect(replies).toContainText("1 reply");
    await message.getByRole("button", { name: "Delete message", exact: true }).press("Enter");
    await expect(question).toContainText("Its reply will stay.");
    await question.getByRole("button", { name: "Delete" }).press("Enter");
    await expect(message).toContainText("This message was removed");
    await expect(replies).toContainText("1 reply");

    // And the thread takes another. The deleted reply keeps its place.
    await replies.press("Enter");
    const panel = page.getByRole("complementary", { name: "Thread" });
    await expect(panel.getByText("This message was removed")).toHaveCount(2);
    await panel.getByRole("textbox").fill("still open");
    await panel.getByRole("textbox").press("Enter");
    await expect(replies).toContainText("2 replies");
    await expect(panel.locator("header")).toContainText("2 replies");
    await page.close();
  });

  test("a moderator deletes somebody else's with them, by keyboard", async ({ page, request }) => {
    const { root, body } = await thread(request, author, 2);
    await page.goto(`/rooms/${room.id}`);
    const message = page.locator(`[id="message-${root}"]`);
    const question = await askFromMenu(page, message);
    const replies = message.getByRole("button", { name: /\d repl/ });
    await expect(replies).toContainText("2 replies");

    const too = question.getByRole("checkbox", { name: "Delete the replies too" });
    await expect(too).not.toBeChecked();
    await expect(question).toContainText("Its 2 replies will stay.");
    await page.keyboard.press("Shift+Tab");
    await expect(too).toBeFocused();
    await page.keyboard.press("Space");
    await expect(too).toBeChecked();
    await expect(question).not.toContainText("will stay");
    await question.getByRole("button", { name: "Delete" }).press("Enter");

    await expect(message).toContainText("This message was removed");
    await expect(replies).toHaveCount(0);
    // Gone already, so it is not offered again.
    await message.click({ button: "right" });
    await expect(page.getByRole("menuitem", { name: "Delete message", exact: true })).toHaveCount(
      0,
    );
    const left = await request.get(`/api/rooms/${room.id}/threads/${encodeURIComponent(root)}`, {
      headers: moderator,
    });
    expect(await left.text()).not.toContain(body);
  });

  test("the replies button goes with the last reply", async ({ page, request }) => {
    const { root, answers } = await thread(request, moderator, 1);
    await page.goto(`/rooms/${room.id}`);
    const message = page.locator(`[id="message-${root}"]`);
    const replies = message.getByRole("button", { name: /\d repl/ });
    await replies.press("Enter");
    const panel = page.getByRole("complementary", { name: "Thread" });
    await expect(panel.locator("header")).toContainText("1 reply");

    // Somebody else's reply, from its menu in the thread.
    const reply = panel.locator(`[data-message-id="${answers[0]}"]`);
    const asked = await askFromMenu(page, reply);
    await asked.getByRole("button", { name: "Delete" }).press("Enter");
    await expect(replies).toHaveCount(0);
    await expect(panel.locator("header")).toContainText("0 replies");
    await expect(panel.getByText("This message was removed")).toBeVisible();
    // Its place is still shown, so the thread is not one nobody answered.
    await expect(panel.getByText("No replies yet")).toHaveCount(0);

    // With nothing left to say about replies, the question says nothing.
    await message.getByRole("button", { name: "Delete message", exact: true }).press("Enter");
    const question = page.getByRole("dialog", { name: "Delete this message?" });
    await expect(question).not.toContainText("stay");
    await expect(question.getByRole("checkbox")).toHaveCount(0);
  });

  test("both follow the permission in this channel", async ({ browser, request }) => {
    const theirs = (await thread(request, moderator, 1)).root;
    const own = (await thread(request, author, 1)).root;
    const asAuthor = await browser.newPage({ storageState: authorState });
    const somebodyElses = asAuthor.locator(`[id="message-${theirs}"]`);
    const offered = asAuthor.getByRole("menuitem", { name: "Delete message", exact: true });

    await asAuthor.goto(`/rooms/${room.id}`);
    await menuOf(asAuthor, somebodyElses);
    await expect(offered).toHaveCount(0);
    await asAuthor.keyboard.press("Escape");
    // Nor on a reply, in the thread.
    await asAuthor
      .locator(`[id="message-${own}"]`)
      .getByRole("button", { name: /\d repl/ })
      .press("Enter");
    const panel = asAuthor.getByRole("complementary", { name: "Thread" });
    await menuOf(asAuthor, panel.locator("[data-message-id]").last());
    await expect(offered).toHaveCount(0);

    // A role that may, in this channel only.
    const made = await request.post("/api/admin/roles", {
      data: { name: `keeper-${Date.now().toString(36)}` },
    });
    expect(made.ok()).toBeTruthy();
    const role = `/api/admin/roles/${(await made.json()).id}`;
    const me = await (await request.get("/api/me", { headers: author })).json();
    try {
      const granted = await request.put(`${role}/permissions`, {
        data: { permission: "message.delete.any", channel: room.id, granted: true },
      });
      expect(granted.ok()).toBeTruthy();
      const given = await request.post(`${role}/members`, { data: { user: me.id } });
      expect(given.ok()).toBeTruthy();

      await asAuthor.reload();
      const question = await askFromMenu(asAuthor, somebodyElses);
      await expect(question).toContainText("Its reply will stay.");
      await expect(question.getByRole("checkbox")).not.toBeChecked();
      await question.getByRole("button", { name: "Delete" }).press("Enter");
      await expect(somebodyElses).toContainText("This message was removed");
    } finally {
      await request.delete(role);
      await asAuthor.close();
    }
  });

  test("a moderator is offered it once they have joined", async ({ page, request }) => {
    const slug = `unjoined-${Date.now().toString(36)}`;
    const made = await request.post("/api/rooms", { data: { slug, name: slug, topic: "" } });
    const { id } = await made.json();
    await request.post(`/api/rooms/${id}/join`, { headers: author, data: {} });
    const uploaded = await request.post(`/api/rooms/${id}/attachments`, {
      headers: author,
      multipart: {
        file: { name: "stage.png", mimeType: "image/png", buffer: png([90, 40, 20]) },
      },
    });
    const sent = await request.post(`/api/rooms/${id}/messages`, {
      headers: author,
      data: { body: "somebody else's", attachmentIds: [(await uploaded.json()).id] },
    });
    expect(sent.ok()).toBeTruthy();
    expect((await request.post(`/api/rooms/${id}/leave`, { data: {} })).ok()).toBeTruthy();

    await page.goto(`/rooms/${id}`);
    const message = page.locator(`[id="message-${(await sent.json()).id}"]`);
    const whole = page.getByRole("menuitem", { name: "Delete message", exact: true });
    const photo = page.getByRole("menuitem", { name: "Delete photo", exact: true });
    await menuOf(page, message);
    await expect(whole).toHaveCount(0);
    await expect(photo).toHaveCount(0);
    await page.keyboard.press("Escape");

    await page.getByRole("button", { name: "Join", exact: true }).press("Enter");
    await expect(page.getByRole("textbox", { name: /message/i })).toBeVisible();
    await menuOf(page, message);
    await expect(photo).toBeVisible();
    await page.keyboard.press("Escape");
    const question = await askFromMenu(page, message);
    await question.getByRole("button", { name: "Delete" }).press("Enter");
    await expect(message).toContainText("This message was removed");
  });
});
