import {
  type APIRequestContext,
  expect,
  type Locator,
  type Page,
  request as playwrightRequest,
  test,
} from "@playwright/test";

/*
 * Reading a long conversation back, and going to an old message in one.
 *
 * What only a browser can show is whether the reader keeps their place: that
 * the message being read stays where it is on the screen while older ones are
 * added above it.
 *
 * A channel of this file's own for each engine, long enough for three pages,
 * with one sign-in for whoever is reading and one for somebody else in it: the
 * reader's own messages are not news to them.
 */

const COUNT = 250;
const password = "correct horse battery staple";
// One neighbour across runs and engines: registration is limited per address.
const neighbour = "neighbour";
const run = Date.now().toString(36);
const said = (n: number) => `${run} message number ${n}.`;

let outside: APIRequestContext;
let authorised: Record<string, string>;
let somebodyElse: Record<string, string>;
let channel: { id: string; name: string };
let messages: { id: string }[];

async function post(path: string, data: unknown, headers = authorised) {
  const response = await outside.post(path, { headers, data });
  expect(response.ok(), `${path} was refused: ${await response.text()}`).toBeTruthy();
  return response.json();
}

test.beforeAll(async ({ baseURL }, testInfo) => {
  testInfo.setTimeout(120_000);
  outside = await playwrightRequest.newContext({ baseURL: baseURL! });
  const signIn = async (username: string) => {
    const signedIn = await outside.post("/api/auth/signin", { data: { username, password } });
    return signedIn.ok() ? { Authorization: `Bearer ${(await signedIn.json()).token}` } : undefined;
  };
  authorised = (await signIn("founder"))!;
  expect(authorised, "could not sign in to write the conversation").toBeTruthy();
  let other = await signIn(neighbour);
  if (!other) {
    await outside.post("/api/auth/register", { data: { username: neighbour, password } });
    other = await signIn(neighbour);
  }
  expect(other, "there is nobody else to write anything").toBeTruthy();
  somebodyElse = other!;

  const slug = `long-${testInfo.project.name}-${Date.now().toString(36)}`;
  channel = await post("/api/rooms", { slug, name: slug, topic: "A long conversation" });
  await post(`/api/rooms/${channel.id}/join`, {}, somebodyElse);
  messages = [];
  for (let n = 1; n <= COUNT; n += 1) {
    messages.push(await post(`/api/rooms/${channel.id}/messages`, { body: said(n) }));
  }
  // On the page above the latest, which is read by scrolling up.
  for (let n = 100; n <= 150; n += 1) {
    for (const emoji of ["👍", "🎉", "❤️"]) {
      const reacted = await outside.put(
        `/api/rooms/${channel.id}/messages/${encodeURIComponent(messages[n - 1]!.id)}/reactions`,
        { headers: authorised, data: { emoji } },
      );
      expect(reacted.ok(), "the reaction was refused").toBeTruthy();
    }
  }
});

test.afterAll(() => outside?.dispose());

const message = (page: Page, n: number) => page.getByText(said(n), { exact: true });
const timeline = (page: Page) => page.locator("[aria-busy]").filter({ has: page.locator("time") });
const back = (page: Page) => page.getByRole("button", { name: /back to latest/i });

async function open(page: Page, query = "") {
  await page.goto(`/rooms/${channel.id}${query}`);
  await page.getByRole("textbox", { name: /message/i }).waitFor();
}

/*
 * Whether the browser may keep the reader's place by itself. WebKit, which the
 * desktop application runs on, never does, so the place has to be kept
 * without it; and keeping it must not be done twice where it is allowed.
 */
const anchorings = ["as it comes", "none"] as const;

async function withAnchoring(page: Page, anchoring: (typeof anchorings)[number]) {
  if (anchoring === "none") {
    await page.addStyleTag({ content: "[aria-busy] { overflow-anchor: none !important; }" });
  }
}

/** Once what has changed has been laid out, and anything answering that has run. */
async function drawn(page: Page) {
  await page.evaluate(
    () => new Promise((done) => requestAnimationFrame(() => requestAnimationFrame(done))),
  );
}

/** Holds matching requests until released. */
async function hold(page: Page, url: RegExp) {
  let release = () => {};
  const held = new Promise<void>((resolve) => (release = resolve));
  await page.route(url, async (route) => {
    await held;
    await route.continue();
  });
  return () => release();
}

async function topOf(locator: Locator) {
  return (await locator.boundingBox())!.y;
}

for (const anchoring of anchorings) {
  test(`scrolling up reaches the first message and keeps the place, anchoring ${anchoring}`, async ({
    page,
  }) => {
    // Draws three pages, which a busy machine takes its time over.
    test.slow();
    await open(page);
    await withAnchoring(page, anchoring);
    await expect(message(page, COUNT)).toBeInViewport();
    await expect(message(page, COUNT - 100)).toHaveCount(0);

    for (const first of [COUNT - 99, COUNT - 199]) {
      /*
       * The page is held until the reader's place has been measured, so what is
       * compared is before and after rather than after and after.
       */
      const release = await hold(page, /\/messages\?before=/);

      const reading = message(page, first + 2);
      await timeline(page).evaluate((element) => (element.scrollTop = 0));
      await expect(timeline(page)).toHaveAttribute("aria-busy", "true");
      // Moved on while the page is on its way, as somebody still scrolling does.
      await timeline(page).evaluate((element) => (element.scrollTop = 30));
      await expect(reading).toBeInViewport();
      const before = await topOf(reading);

      release();
      await expect(message(page, first - 1)).toHaveCount(1, { timeout: 20_000 });
      expect(Math.abs((await topOf(reading)) - before)).toBeLessThanOrEqual(4);
      await page.unroute(/\/messages\?before=/);
    }

    await timeline(page).evaluate((element) => (element.scrollTop = 0));
    await expect(message(page, 1)).toBeInViewport();
    await expect(page.getByText("This is the beginning of the conversation")).toBeVisible();
    // All of it is there, once each and in order.
    const numbers = await page
      .getByText(new RegExp(`^${run} message number \\d+\\.$`))
      .evaluateAll((all) => all.map((one) => Number(/(\d+)\.$/.exec(one.textContent!.trim())![1])));
    expect(numbers).toEqual(Array.from({ length: COUNT }, (_, index) => index + 1));
  });

  test(`the place is kept while what is above it settles, anchoring ${anchoring}`, async ({
    page,
  }) => {
    await open(page);
    await expect(message(page, COUNT)).toBeInViewport();
    await withAnchoring(page, anchoring);

    const older = await hold(page, /\/messages\?before=/);
    const reading = message(page, COUNT - 97);
    await timeline(page).evaluate((element) => (element.scrollTop = 0));
    await expect(timeline(page)).toHaveAttribute("aria-busy", "true");
    await timeline(page).evaluate((element) => (element.scrollTop = 30));
    await expect(reading).toBeInViewport();
    const before = await topOf(reading);

    // The page first, and the reactions on it a while after.
    const reactions = await hold(page, /\/reactions\?event=/);
    older();
    await expect(message(page, 100)).toHaveCount(1, { timeout: 20_000 });
    await drawn(page);
    expect(Math.abs((await topOf(reading)) - before)).toBeLessThanOrEqual(4);
    reactions();
    await expect(page.getByRole("button", { name: /🎉/ })).toHaveCount(51);
    await drawn(page);
    expect(Math.abs((await topOf(reading)) - before), "reactions moved it").toBeLessThanOrEqual(4);

    // Something above that turns out to be taller, as a picture or a preview does.
    const grow = (n: number, scrollBy: number) =>
      message(page, n).evaluate((element, by) => {
        element.style.minHeight = "240px";
        element.closest("[aria-busy]")!.scrollTop += by;
      }, scrollBy);
    await grow(140, 0);
    await drawn(page);
    expect(Math.abs((await topOf(reading)) - before), "a picture moved it").toBeLessThanOrEqual(4);

    // And while the reader is scrolling, which is theirs to do.
    await grow(130, -40);
    await drawn(page);
    expect(Math.abs((await topOf(reading)) - before - 40)).toBeLessThanOrEqual(4);
  });
}

test("opening a conversation reads one page of it", async ({ page }) => {
  const asked: string[] = [];
  page.on("request", (request) => {
    if (/\/messages(\?|$)/.test(request.url()) && request.method() === "GET") {
      asked.push(request.url());
    }
  });
  await open(page);
  await expect(message(page, COUNT)).toBeInViewport();
  await page.waitForTimeout(1500);
  expect(asked, "a page nobody scrolled to was read").toHaveLength(1);
});

test("an old message is gone to, and the latest returned to", async ({ page }) => {
  await open(page);
  await expect(message(page, COUNT)).toBeInViewport();

  await page.keyboard.press("Control+k");
  const palette = page.getByRole("dialog", { name: /search/i });
  await palette.getByRole("textbox").fill(said(10));
  await palette.getByRole("button", { name: /message number 10$/ }).click();

  await expect(message(page, 10)).toBeInViewport();
  await expect(message(page, COUNT)).toHaveCount(0);
  await expect(
    page.getByRole("status").filter({ hasText: said(10) }),
    "arriving was not announced",
  ).toBeAttached();
  await expect(back(page)).toBeVisible();

  // Something said meanwhile waits, and does not move the reader.
  const place = await topOf(message(page, 10));
  const fresh = `${run} said meanwhile`;
  await post(`/api/rooms/${channel.id}/messages`, { body: fresh }, somebodyElse);
  await expect(back(page)).toContainText("1 new");
  await expect(page.getByRole("status").filter({ hasText: "1 new" })).toBeAttached();
  await expect(page.getByText(fresh, { exact: true })).toHaveCount(0);
  expect(Math.abs((await topOf(message(page, 10))) - place)).toBeLessThanOrEqual(4);

  // From the keyboard, as anybody might.
  await back(page).focus();
  await page.keyboard.press("Enter");
  await expect(page.getByText(fresh, { exact: true })).toBeInViewport();
  await expect(back(page)).toHaveCount(0);
  await expect(timeline(page)).toBeFocused();
});

test("an old page can be read forward to the latest", async ({ page }) => {
  await open(page, `?at=${encodeURIComponent(messages[9]!.id)}`);
  await expect(message(page, 10)).toBeInViewport();

  await expect(async () => {
    await timeline(page).evaluate((element) => (element.scrollTop = element.scrollHeight));
    await expect(message(page, COUNT)).toBeInViewport({ timeout: 300 });
  }).toPass({ timeout: 20_000 });
  await expect(back(page)).toHaveCount(0);
});

test("a dropped connection leaves an old page where it was", async ({ page, context }) => {
  await open(page, `?at=${encodeURIComponent(messages[99]!.id)}`);
  await expect(message(page, 100)).toBeInViewport();
  const place = await topOf(message(page, 100));

  await context.setOffline(true);
  const missed = `${run} said while away`;
  await post(`/api/rooms/${channel.id}/messages`, { body: missed }, somebodyElse);
  await context.setOffline(false);

  await expect(back(page)).toContainText("1 new", { timeout: 30_000 });
  expect(Math.abs((await topOf(message(page, 100))) - place)).toBeLessThanOrEqual(4);

  await back(page).click();
  await expect(page.getByText(missed, { exact: true })).toHaveCount(1);
});

test("a gap too long to repeat is read again without moving the reader", async ({ page }) => {
  /*
   * The server says so after hundreds of events. Here it is said for it, and
   * an edit is kept from arriving, which is what such a gap loses.
   */
  let toPage: ((data: string) => void) | undefined;
  let dropping = false;
  await page.routeWebSocket(/\/api\/live/, (socket) => {
    const server = socket.connectToServer();
    toPage = (data) => socket.send(data);
    server.onMessage((data) => {
      if (!dropping) socket.send(data);
    });
  });
  await open(page, `?at=${encodeURIComponent(messages[119]!.id)}`);
  await expect(message(page, 120)).toBeInViewport();
  const place = await topOf(message(page, 120));

  dropping = true;
  const edited = `${run} reworded`;
  const change = await outside.patch(
    `/api/rooms/${channel.id}/messages/${encodeURIComponent(messages[120]!.id)}`,
    { headers: authorised, data: { body: edited } },
  );
  expect(change.ok(), "the edit was refused").toBeTruthy();
  dropping = false;
  toPage!(JSON.stringify({ type: "resync", roomId: channel.id }));

  await expect(page.getByText(edited, { exact: true })).toBeVisible();
  expect(Math.abs((await topOf(message(page, 120))) - place)).toBeLessThanOrEqual(4);
  await expect(back(page)).toBeVisible();
});

test("a reader who has scrolled up is told of a message rather than taken to it", async ({
  page,
}) => {
  await open(page);
  await expect(message(page, COUNT)).toBeInViewport();
  await timeline(page).evaluate((element) => (element.scrollTop -= 1500));
  const place = await timeline(page).evaluate((element) => element.scrollTop);

  const fresh = `${run} below the reader`;
  await post(`/api/rooms/${channel.id}/messages`, { body: fresh }, somebodyElse);
  await expect(back(page)).toContainText("1 new");
  expect(await timeline(page).evaluate((element) => element.scrollTop)).toBe(place);

  await back(page).click();
  await expect(page.getByText(fresh, { exact: true })).toBeInViewport();
  await expect(back(page)).toHaveCount(0);
});

test("a reply on an old message opens its thread", async ({ page }) => {
  const root = messages[29]!;
  const body = `${run} a reply far back`;
  const reply = await post(
    `/api/rooms/${channel.id}/threads/${encodeURIComponent(root.id)}/replies`,
    { body },
  );

  await open(page, `?at=${encodeURIComponent(reply.id)}`);
  await expect(page.getByText(body, { exact: true })).toBeInViewport();
  // And the channel behind it is at the message it answers.
  await expect(message(page, 30).first()).toBeInViewport();
});

test("a message that is gone is said to be, and the view stays", async ({ page }) => {
  await open(page, "?at=%24nothing");
  await expect(page.getByText("That message is no longer here")).toBeVisible();
  await expect(back(page)).toHaveCount(0);
  await expect(message(page, COUNT)).toHaveCount(1);
});

test("of two jumps that overlap, the second is where the reader ends", async ({ page }) => {
  const pin = await outside.put(
    `/api/rooms/${channel.id}/messages/${encodeURIComponent(messages[239]!.id)}/pin`,
    { headers: authorised },
  );
  expect(pin.ok(), "the message could not be pinned").toBeTruthy();

  const release = await hold(page, /\/messages\?around=/);
  const asked = page.waitForRequest(/\/messages\?around=/);
  await open(page, `?at=${encodeURIComponent(messages[9]!.id)}`);
  await asked;
  await page.getByRole("button", { name: /pinned/i }).click();
  await page
    .getByRole("listitem")
    .getByRole("button", { name: said(240) })
    .click();
  const target = timeline(page).getByText(said(240), { exact: true });
  await expect(target).toBeInViewport();

  const answered = page.waitForResponse(/\/messages\?around=/);
  release();
  await answered;
  await drawn(page);
  await expect(target).toBeInViewport();
  await expect(message(page, 10)).toHaveCount(0);
});

test("sending from an old page goes to the message sent", async ({ page }) => {
  await open(page, `?at=${encodeURIComponent(messages[9]!.id)}`);
  await expect(message(page, 10)).toBeInViewport();

  // Refused first: the words are kept, and so is the view.
  const url = new RegExp(`/api/rooms/${channel.id}/messages$`);
  await page.route(url, (route) =>
    route.fulfill({ status: 403, json: { error: { code: "forbidden", message: "Not now" } } }),
  );
  const mine = `${run} sent from far back`;
  const composer = page.getByRole("textbox", { name: /message/i });
  await composer.fill(mine);
  await composer.press("Enter");
  await expect(page.getByRole("alert")).toBeVisible();
  await expect(composer).toHaveValue(mine);
  await expect(message(page, 10)).toBeInViewport();
  await expect(back(page)).toBeVisible();

  await page.unroute(url);
  await composer.press("Enter");
  await expect(timeline(page).getByText(mine, { exact: true })).toBeInViewport();
  await expect(composer).toHaveValue("");
  await expect(back(page)).toHaveCount(0);
});

test("what the reader sends from elsewhere is not news, and does not move them", async ({
  page,
}) => {
  await open(page, `?at=${encodeURIComponent(messages[9]!.id)}`);
  await expect(message(page, 10)).toBeInViewport();
  const place = await topOf(message(page, 10));

  // Their other device, then somebody else: one is counted.
  await post(`/api/rooms/${channel.id}/messages`, { body: `${run} from my telephone` });
  await post(`/api/rooms/${channel.id}/messages`, { body: `${run} from her` }, somebodyElse);
  await expect(back(page)).toContainText("1 new");
  expect(Math.abs((await topOf(message(page, 10))) - place)).toBeLessThanOrEqual(4);

  // Nor does a reply in a thread move the channel behind it.
  const row = page.locator(`[id="message-${messages[9]!.id}"]`);
  await row.hover();
  await row.getByRole("button", { name: "Reply in thread" }).click();
  const boxes = page.getByRole("textbox", { name: /message|reply/i });
  await expect(boxes).toHaveCount(2);
  await expect(page.getByText(said(10), { exact: true })).toHaveCount(2);
  await drawn(page);
  const beside = await topOf(row);
  const reply = `${run} in the thread`;
  await boxes.last().fill(reply);
  await boxes.last().press("Enter");
  await expect(page.getByText(reply, { exact: true })).toBeVisible();
  await drawn(page);
  await expect(row).toBeInViewport();
  expect(Math.abs((await topOf(row)) - beside)).toBeLessThanOrEqual(4);
  await expect(back(page)).toContainText("1 new");
});
