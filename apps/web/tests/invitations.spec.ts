import {
  type APIRequestContext,
  expect,
  type Locator,
  type Page,
  request as playwrightRequest,
  test,
} from "@playwright/test";

import { violations } from "./axe.helpers";
import { becomes, PASSWORD, sessionOf } from "./people";
import { asFounder } from "./stored-session";

/*
 * An invitation, from the link somebody was sent to the channel it is for.
 *
 * With the first-arrival checks, because two of these make an account and a
 * server lets one address make five in an hour: with the introduction's two and
 * the outsider's, that is all five.
 */

const REFUSAL = "This invitation can't be used. Ask for a new one.";
const run = Date.now().toString(36);

let api: APIRequestContext;
let baraza: string;
let channels = 0;

test.beforeAll(async ({ baseURL }) => {
  api = await playwrightRequest.newContext({
    baseURL,
    storageState: { cookies: [], origins: [] },
    extraHTTPHeaders: asFounder(),
  });
  const server = await (await api.get("/api/server")).json();
  baraza = server.branding?.name || server.name;
});
test.afterAll(() => api.dispose());

/** A private channel and one invitation to it, good for a single person. */
async function invitation() {
  const slug = `siri-${run}-${++channels}`;
  const created = await api.post("/api/rooms", {
    data: { slug, name: `Siri ${run} ${channels}`, visibility: "private" },
  });
  expect(created.ok(), await created.text()).toBeTruthy();
  const room = (await created.json()) as { id: string; name: string };
  const issued = await api.post(`/api/rooms/${room.id}/invitations`, {
    data: { maxUses: 1, withCode: true },
  });
  expect(issued.ok(), await issued.text()).toBeTruthy();
  const { token, code } = (await issued.json()) as { token: string; code: string };
  return { room, token, code, link: `/invite/${token}` };
}

/** Who may sign up, for as long as a check runs. */
async function whileRegistrationIs(policy: string, check: () => Promise<void>) {
  const set = async (value: string) => {
    const answer = await api.put("/api/admin/settings/registration.policy", { data: { value } });
    expect(answer.ok(), await answer.text()).toBeTruthy();
  };
  await set(policy);
  try {
    await check();
  } finally {
    await set("open");
  }
}

const invited = (page: Page) =>
  page.getByRole("heading", { name: `You have been invited to ${baraza}` });
const field = (page: Page) => page.getByLabel(/^invitation/i);

async function signUp(page: Page, username: string) {
  await page.getByLabel(/^username/i).fill(username);
  await page.getByLabel(/^password/i).fill(PASSWORD);
  await page.getByRole("button", { name: "Create account" }).click();
}

async function inChannel(page: Page, room: { id: string; name: string }) {
  await expect(page).toHaveURL(new RegExp(`/rooms/${room.id}`));
  await expect(page.getByRole("heading", { name: room.name }).first()).toBeVisible();
}

test("a new person follows a link, signs up and is in the channel", async ({ page }) => {
  const { room, token, link } = await invitation();
  // As it arrives from an app that adds something to every link it carries.
  await page.goto(`${link}/?fbclid=x`);
  await expect(invited(page)).toBeVisible();

  // Before anybody has said who they are, only the baraza is named: here, in
  // the title, and in what another app shows of the link.
  await expect(page).toHaveTitle(new RegExp(baraza));
  await expect(page.locator("body")).not.toContainText(room.name);
  const preview = (await (await page.request.get(link)).text()).split("</head>")[0]!;
  expect(preview).toContain(`content="You have been invited to ${baraza}"`);
  for (const secret of [room.name, token]) {
    expect(await page.title()).not.toContain(secret);
    expect(preview).not.toContain(secret);
  }
  expect(await violations(page)).toEqual([]);

  await page.getByRole("link", { name: "Create an account" }).click();
  await expect(field(page)).toHaveValue(token);
  expect((await field(page).boundingBox())!.height).toBeGreaterThanOrEqual(44);
  await signUp(page, `mgeni${run}`);
  await inChannel(page, room);
});

test("somebody with an account signs in, comes back to the link and joins", async ({
  page,
  baseURL,
}) => {
  await sessionOf(baseURL!, "outsider");
  const { room, link } = await invitation();
  await page.goto(`${link}?fbclid=x`);
  await page.getByRole("link", { name: "Sign in" }).click();
  await page.getByLabel("Username or email").fill("outsider");
  await page.getByLabel("Password").fill(PASSWORD);
  await page.getByRole("button", { name: "Sign in", exact: true }).click();

  await expect(page).toHaveURL(new RegExp(`${link}$`));
  await expect(page.getByText("founder has invited you to a channel.")).toBeVisible();
  await expect(page.getByText(room.name)).toBeVisible();
  await expect(page).not.toHaveTitle(new RegExp(room.name));
  expect(await violations(page)).toEqual([]);

  // Opening it let nobody in; pressing Join does.
  const members = async () =>
    (await (await api.get(`/api/rooms/${room.id}/members`)).json()).length;
  expect(await members()).toBe(1);
  await page.getByRole("button", { name: "Join" }).click();
  await inChannel(page, room);
  expect(await members()).toBe(2);

  // Followed again, it goes straight there.
  await page.goto(link);
  await inChannel(page, room);
});

test("a second step on the way in still leads back to the link", async ({ page, baseURL }) => {
  const session = await sessionOf(baseURL!, "outsider");
  const { room, link } = await invitation();
  // The account has no second step, so the server's part of one is played here.
  await page.route("**/api/auth/signin", (route) =>
    route.fulfill({
      json: {
        secondFactorRequired: true,
        ticket: "ticket",
        expiresAt: new Date(Date.now() + 600_000).toISOString(),
        methods: { code: true, passkey: false, email: false },
        recoveryCodesLeft: 5,
      },
    }),
  );
  await page.route("**/api/auth/second-factor", async (route) => {
    await becomes(page.context(), baseURL!, session);
    const user = await (await api.get("/api/me", { headers: session.headers })).json();
    await route.fulfill({ json: { user, token: session.token, recoveryCodesLeft: 5 } });
  });

  await page.goto(link);
  await page.getByRole("link", { name: "Sign in" }).click();
  await page.getByLabel("Username or email").fill("outsider");
  await page.getByLabel("Password").fill(PASSWORD);
  await page.getByRole("button", { name: "Sign in", exact: true }).click();
  await page.getByLabel(/^code/i).fill("123456");
  await page.keyboard.press("Enter");

  await expect(page).toHaveURL(new RegExp(`${link}$`));
  await expect(page.getByText(room.name)).toBeVisible();
});

test("where an account needs an invitation, the short code is enough", async ({ page }) => {
  const { room, token, code } = await invitation();
  await whileRegistrationIs("invitation", async () => {
    await page.goto("/register");
    await expect(field(page)).toBeVisible();
    await signUp(page, `msimbo${run}`);
    await expect(page.getByText("You need an invitation to create an account here.")).toBeVisible();

    // Another baraza's invitation is that one's to hear about, not this one's.
    let asked = 0;
    page.on("request", (request) => {
      if (request.url().includes("/api/auth/register")) asked++;
    });
    await field(page).fill(`https://elsewhere.example/invite/${token}`);
    await page.getByRole("button", { name: "Create account" }).click();
    await expect(page.getByText(REFUSAL)).toBeVisible();
    expect(asked).toBe(0);

    // One that is no good is refused in the same words by this one, played
    // here because each refusal spends one of the five.
    await page.route(
      "**/api/auth/register",
      (route) =>
        route.fulfill({
          status: 403,
          json: { message: "that invitation cannot be used", code: "invitation_unusable" },
        }),
      { times: 1 },
    );
    await field(page).fill("AAAAA-AAAAA");
    await page.getByRole("button", { name: "Create account" }).click();
    await expect(page.getByRole("alert").filter({ hasText: REFUSAL })).toBeVisible();

    await field(page).fill(`${code.slice(0, 5).toLowerCase()}-${code.slice(5)}`);
    await page.getByRole("button", { name: "Create account" }).click();
    await inChannel(page, room);
  });
});

test.describe("where the page did not know that an invitation is needed", () => {
  // So that the answers below are the ones the page is given, and nothing kept.
  test.use({ serviceWorkers: "block" });

  // Played here, since each refusal spends one of the five.
  const refuse = async (page: Page) => {
    const sent: (string | undefined)[] = [];
    await page.route("**/api/auth/register", (route) => {
      const { invitation } = route.request().postDataJSON() as { invitation?: string };
      sent.push(invitation);
      const code = invitation ? "invitation_unusable" : "invitation_required";
      return route.fulfill({ status: 403, json: { message: "refused", code } });
    });
    return sent;
  };
  const describedAs = (page: Page, registration?: string) =>
    page.route("**/api/server", async (route) => {
      const response = await route.fetch();
      await route.fulfill({ json: { ...(await response.json()), registration } });
    });

  test("being refused for want of one brings the box", async ({ page }) => {
    await describedAs(page, "open");
    const sent = await refuse(page);
    await page.goto("/register");
    await expect(page.getByRole("button", { name: "Create account" })).toBeVisible();
    await signUp(page, `sanduku${run}`);
    await expect(page.getByRole("alert")).toContainText("You need an invitation");

    await field(page).fill("AAAAA-AAAAA");
    await page.getByRole("button", { name: "Create account" }).click();
    await expect(page.getByRole("alert").filter({ hasText: REFUSAL })).toBeVisible();
    expect(sent).toEqual([undefined, "AAAAAAAAAA"]);
  });

  test("a server that does not say has the box, which may be left empty", async ({ page }) => {
    await describedAs(page);
    const sent = await refuse(page);
    await page.goto("/register");
    await expect(field(page)).toBeVisible();
    await signUp(page, `sanduku${run}`);
    await expect(page.getByRole("alert")).toContainText("You need an invitation");
    expect(sent).toEqual([undefined]);
  });
});

test("a refusal on the way back from a provider is in the same words", async ({ page }) => {
  const refused = (code: string) => ({ status: 403, json: { message: "refused", code } });
  const answers = [
    refused("invitation_unusable"),
    { json: { status: "link-offered", email: "mtu@example.org" } },
    refused("invitation_required"),
  ];
  await page.route("**/api/auth/oauth/finish", (route) => route.fulfill(answers.shift()!));

  await page.goto("/signin#oauth=handle");
  await expect(page.getByRole("alert").filter({ hasText: REFUSAL })).toBeVisible();

  // And where it is this page that asks for an account of its own.
  await page.goto("/register");
  await page.goto("/signin#oauth=handle");
  await page.getByRole("button", { name: "Create a separate account" }).click();
  await expect(page.getByText("You need an invitation to create an account here.")).toBeVisible();
});

test("where nobody new is taken, the link offers only signing in", async ({ page }) => {
  await whileRegistrationIs("closed", async () => {
    await page.goto("/invite/anything");
    await expect(page.getByRole("link", { name: "Sign in" })).toBeVisible();
    await expect(page.getByRole("link", { name: "Create an account" })).toHaveCount(0);
  });
});

test("a link that cannot be used says one thing", async ({ page, baseURL }) => {
  await becomes(page.context(), baseURL!, await sessionOf(baseURL!, "outsider"));
  await page.goto("/invite/invented");
  await expect(page.getByRole("alert").filter({ hasText: REFUSAL })).toBeVisible();
  await expect(page.getByRole("button", { name: "Join" })).toHaveCount(0);
});

test.describe("a code to show", () => {
  // So that the baraza's address below is the one the page is given.
  test.use({ serviceWorkers: "block" });

  /** An address that is not the page's, as a desktop's pages have. */
  const ADDRESS = "https://chat.example.org";
  type Issued = { url?: string };

  /** This page as somebody's, on a baraza that has an address of its own. */
  async function as(page: Page, baseURL: string, headers: { Authorization: string }) {
    const token = headers.Authorization.replace("Bearer ", "");
    await becomes(page.context(), baseURL, { token, headers });
    await page.route("**/api/server", async (route) => {
      const response = await route.fetch();
      await route.fulfill({ json: { ...(await response.json()), canonicalAddress: ADDRESS } });
    });
    await page.route(/\/api\/(rooms\/[^/]+|admin)\/invitations$/, async (route) => {
      if (route.request().method() !== "POST") return route.continue();
      const response = await route.fetch();
      const issued = (await response.json()) as Issued;
      if (issued.url) issued.url = ADDRESS + new URL(issued.url, ADDRESS).pathname;
      await route.fulfill({ response, json: issued });
    });
  }
  const inMenu = async (page: Page, name: string) => {
    await page.locator("[data-conversation-menu]").click();
    await page.getByRole("menuitem", { name: "Mute" }).or(page.getByText("Mute")).first().waitFor();
    return page.getByRole("menuitem", { name });
  };
  const dialog = (page: Page) => page.getByRole("dialog");
  const path = async (page: Page) => {
    const link = dialog(page).getByText(new RegExp(`^${ADDRESS}/`));
    return new URL((await link.textContent())!.trim()).pathname;
  };

  /** The day that many days from now, with the year where it is another. */
  const day = (days: number) => {
    const when = new Date(Date.now() + days * 86_400_000);
    const year = when.getFullYear() === new Date().getFullYear() ? undefined : "numeric";
    return new Intl.DateTimeFormat("en-GB", { day: "numeric", month: "long", year }).format(when);
  };

  test("lets somebody into a private channel, until it is cancelled", async ({
    page,
    browser,
    baseURL,
  }) => {
    // Two people, two codes and three looks for barriers.
    test.slow();
    const outsider = await sessionOf(baseURL!, "outsider");
    const { room } = await invitation();
    await as(page, baseURL!, asFounder());
    await page.goto(`/rooms/${room.id}`);
    await (await inMenu(page, "Invite with a code")).click();
    await expect(dialog(page)).toBeFocused();

    // Seven days unless another time is chosen, said as a date.
    const says = (when: string) => dialog(page).getByText(`Anyone with this code can join ${when}`);
    await expect(says(`until ${day(7)}.`)).toBeVisible();
    for (const control of [
      dialog(page).getByRole("combobox"),
      dialog(page).getByRole("button", { name: "Make a code" }),
      dialog(page).getByRole("button", { name: "Close" }),
    ])
      expect((await control.boundingBox())!.height).toBeGreaterThanOrEqual(44);
    await dialog(page).getByRole("combobox").click();
    await page.getByRole("option", { name: "1 day" }).click();
    await expect(says(`until ${day(1)}.`)).toBeVisible();
    expect(await violations(page)).toEqual([]);

    const make = async () => {
      await dialog(page).getByRole("button", { name: "Make a code" }).click();
      await expect(dialog(page).getByRole("img", { name: `Code for ${room.name}` })).toBeVisible();
      return path(page);
    };
    const first = await make();
    expect(first).toMatch(/^\/invite\/.{40,}$/);
    await expect(says(`until ${day(1)}. The code is shown only once.`)).toBeVisible();
    expect(await violations(page)).toEqual([]);
    await page.keyboard.press("Escape");
    await expect(dialog(page)).toBeFocused();
    await expect(page.getByText(first)).toHaveCount(0);
    await expect(dialog(page).getByRole("listitem").first()).toContainText(`Until ${day(1)}`);
    await expect(dialog(page).getByRole("listitem").last()).toContainText("No end");

    const other = await (await browser.newContext({ baseURL })).newPage();
    try {
      await becomes(other.context(), baseURL!, outsider);
      await other.goto(first);
      await expect(other.getByRole("button", { name: "Join" })).toBeVisible();

      // Cancelled while they look at it: it stops at once.
      const cancel = dialog(page).getByRole("button", { name: "Cancel invitation" });
      await cancel.first().click();
      expect(await violations(page)).toEqual([]);
      // On what changes nothing, so that Enter alone cancels nothing.
      await expect(dialog(page).getByRole("button", { name: "Keep it" })).toBeFocused();
      await page.keyboard.press("Enter");
      await expect(cancel).toHaveCount(2);
      await cancel.first().click();
      await cancel.click();
      await expect(dialog(page).getByText("Cancelled")).toBeVisible();
      await other.getByRole("button", { name: "Join" }).click();
      await expect(other.getByRole("alert").filter({ hasText: REFUSAL })).toBeVisible();

      await other.goto(await make());
      await other.getByRole("button", { name: "Join" }).click();
      await inChannel(other, room);
    } finally {
      await other.context().close();
    }

    // Closed with the keyboard, which goes back to the menu's button.
    await page.keyboard.press("Escape");
    await expect(dialog(page)).toBeFocused();
    await page.keyboard.press("Escape");
    await expect(dialog(page)).toHaveCount(0);
    await expect(page.locator("[data-conversation-menu]")).toBeFocused();

    await (await inMenu(page, "Invite with a code")).click();
    await expect(dialog(page).getByText("Times used: 1")).toBeVisible();
    await expect(dialog(page).getByText("Made by founder").first()).toBeVisible();

    // Straight from the menu: the question keeps the keyboard, on what changes
    // nothing, and does not give it back to the menu behind it.
    await dialog(page).getByRole("button", { name: "Cancel invitation" }).first().click();
    const keep = dialog(page).getByRole("button", { name: "Keep it" });
    await keep.waitFor();
    await page.waitForTimeout(300);
    await expect(keep).toBeFocused({ timeout: 1 });
  });

  test("is a public channel's own page, for any member, and invites nobody", async ({
    page,
    baseURL,
  }) => {
    const outsider = await sessionOf(baseURL!, "outsider");
    const slug = `wazi-${run}`;
    const created = await api.post("/api/rooms", {
      data: { slug, name: `Wazi ${run}`, visibility: "public" },
    });
    const room = (await created.json()) as { id: string; name: string };
    const { headers } = outsider;
    expect((await api.post(`/api/rooms/${room.id}/join`, { headers })).ok()).toBe(true);

    await as(page, baseURL!, headers);
    const asked: string[] = [];
    page.on("request", (each) => {
      if (each.method() === "POST" && each.url().includes("invitations")) asked.push(each.url());
    });
    await page.goto(`/rooms/${room.id}`);
    await (await inMenu(page, "Show the code")).click();
    expect(await path(page)).toBe(`/rooms/${room.id}`);
    expect(asked).toEqual([]);

    // A conversation between two has none.
    await page.keyboard.press("Escape");
    const direct = await api.post("/api/direct", { data: { usernames: ["outsider"] } });
    await page.goto(`/rooms/${((await direct.json()) as { id: string }).id}`);
    await expect(await inMenu(page, "code")).toHaveCount(0);
  });

  test("made before a channel was made public can still be cancelled", async ({
    page,
    baseURL,
  }) => {
    const { room, token } = await invitation();
    const changed = await api.put(`/api/rooms/${room.id}/visibility`, {
      data: { visibility: "public" },
    });
    expect(changed.ok(), await changed.text()).toBe(true);
    await as(page, baseURL!, asFounder());
    await page.goto(`/rooms/${room.id}`);
    await (await inMenu(page, "Show the code")).click();
    expect(await path(page)).toBe(`/rooms/${room.id}`);
    await expect(dialog(page).getByText("Codes already made")).toBeVisible();
    expect(await violations(page)).toEqual([]);

    const cancel = dialog(page).getByRole("button", { name: "Cancel invitation" });
    await cancel.click();
    expect(await violations(page)).toEqual([]);
    await expect(dialog(page).getByRole("button", { name: "Keep it" })).toBeFocused();
    await cancel.click();
    await expect(dialog(page).getByRole("img", { name: `Code for ${room.name}` })).toBeVisible();
    await expect(dialog(page).getByText("Codes already made")).toHaveCount(0);
    expect((await api.post("/api/invitations/look", { data: { token } })).status()).toBe(404);

    await page.keyboard.press("Escape");
    await expect(page.locator("[data-conversation-menu]")).toBeFocused();
  });

  test.describe("on a phone", () => {
    test.skip(({ browserName }) => browserName === "firefox", "cannot pretend to be a phone");
    test.use({ hasTouch: true, isMobile: true, viewport: { width: 390, height: 844 } });

    const tall = async (control: Locator) => {
      await control.waitFor();
      // Not the box it is drawn in, which grows as what it is in appears.
      const height = await control.evaluate((each: HTMLElement) => each.offsetHeight);
      expect(height).toBeGreaterThanOrEqual(44);
    };

    test("has choices a finger can press", async ({ page, baseURL }) => {
      const { room } = await invitation();
      await as(page, baseURL!, asFounder());
      await page.goto(`/rooms/${room.id}`);
      await (await inMenu(page, "Invite with a code")).click();
      await tall(dialog(page).getByRole("button", { name: "Cancel invitation" }));
      await dialog(page).getByRole("combobox").click();
      for (const choice of ["1 day", "7 days", "30 days", "No end"])
        await tall(page.getByRole("option", { name: choice }));
    });

    test("has the code of an invitation to the baraza in reach of a finger", async ({
      page,
      baseURL,
    }) => {
      await as(page, baseURL!, asFounder());
      await page.goto("/people");
      await page.getByRole("button", { name: "Invite", exact: true }).click();
      await dialog(page).getByRole("button", { name: "Close" }).click();
      await tall(page.getByRole("button", { name: "Show the code" }));
    });
  });

  test("invites to the baraza from the People page", async ({ page, baseURL }) => {
    await as(page, baseURL!, asFounder());
    await page.goto("/people");
    await page.getByRole("button", { name: "Invite", exact: true }).click();
    await expect(dialog(page)).toContainText("Anyone with this code can create an account here");
    const link = await path(page);
    await page.keyboard.press("Escape");
    await expect(dialog(page)).toHaveCount(0);
    await page.getByRole("button", { name: "Show the code" }).click();
    expect(await path(page)).toBe(link);
    await page.keyboard.press("Escape");

    await page.getByRole("button", { name: "Cancel invitation" }).first().click();
    await dialog(page).getByRole("button", { name: "Cancel invitation" }).click();
    await expect(page.getByText("Cancelled").first()).toBeVisible();
    await expect(page.getByRole("button", { name: "Show the code" })).toHaveCount(0);
    const secret = link.split("/").at(-1);
    const looked = await api.post("/api/invitations/look", { data: { token: secret } });
    expect(looked.status()).toBe(404);
  });
});
