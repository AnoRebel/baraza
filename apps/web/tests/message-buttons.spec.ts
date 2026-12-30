import { expect, type Locator, type Page, test } from "@playwright/test";

import { png } from "./media.helpers";
import { sessionOf } from "./people";
import { asFounder } from "./stored-session";

/*
 * The buttons beside a message stand beside the message.
 *
 * What is under it — reactions, the line to its thread — once pushed them down
 * until they looked like the next message's. Only a browser knows where they
 * are, so this measures the boxes.
 */

const ids: Record<string, string> = {};
let room = "";

test.beforeAll(async ({ playwright, baseURL }) => {
  const outside = await playwright.request.newContext({ baseURL: baseURL! });
  const me = asFounder();
  const other = (await sessionOf(baseURL!, "neighbour")).headers;
  type Headers = typeof me;
  const post = async (headers: Headers, path: string, data: unknown = {}) => {
    const response = await outside.post(path, { headers, data });
    expect(response.ok(), `${path}: ${await response.text()}`).toBeTruthy();
    return (await response.text()) ? response.json() : undefined;
  };

  const slug = `buttons-${Date.now().toString(36)}`;
  room = (await post(me, "/api/rooms", { slug, name: slug, topic: "" })).id;
  await post(other, `/api/rooms/${room}/join`);

  const say = async (name: string, by: Headers, data: unknown) => {
    const { id } = await post(by, `/api/rooms/${room}/messages`, data);
    ids[name] = id;
    // Together wider than a short message, and a line to a thread under them.
    for (const emoji of ["👍", "❤️", "😂", "🎉"]) {
      const reacted = await outside.put(`/api/rooms/${room}/messages/${id}/reactions`, {
        headers: by,
        data: { emoji },
      });
      expect(reacted.ok(), await reacted.text()).toBeTruthy();
    }
    await post(by, `/api/rooms/${room}/threads/${encodeURIComponent(id)}/replies`, { body: "yes" });
  };
  const long = `${"A long message that has to wrap on any screen. ".repeat(12)}${"m".repeat(90)}`;
  await say("short", other, { body: "ok" });
  await say("own", me, { body: "ok" });
  await say("tall", other, { body: long });
  await say("own tall", me, { body: long });
  const uploaded = await outside.post(`/api/rooms/${room}/attachments`, {
    headers: other,
    multipart: { file: { name: "a.png", mimeType: "image/png", buffer: png([90, 40, 20]) } },
  });
  await say("picture", other, { body: "", attachmentIds: [(await uploaded.json()).id] });
  const ours = await outside.post(`/api/rooms/${room}/attachments`, {
    headers: me,
    multipart: { file: { name: "mine.png", mimeType: "image/png", buffer: png([20, 90, 40]) } },
  });
  await say("own picture", me, { body: "", attachmentIds: [(await ours.json()).id] });
  await outside.dispose();
});

const messageOf = (page: Page, name: string) => page.locator(`[id="message-${ids[name]}"]`);

/** Where each of these is, all looked at in one go. */
const boxesOf = (what: Locator) =>
  what.evaluateAll((all) =>
    all.map((one) => {
      const { left, right, top, bottom, height } = one.getBoundingClientRect();
      return { left, right, bottom, height, middle: (top + bottom) / 2 };
    }),
  );
const boxOf = async (what: Locator) => (await boxesOf(what))[0]!;

const actions = (message: Locator) =>
  message
    .getByRole("button", {
      name: /^(Message actions|Reply in thread|Translate|Edit|Delete message)$/,
    })
    .filter({ visible: true });

/** That these are beside this: six pixels from its edge, and level with it. */
async function beside(what: Locator, controls: Locator, side: "left" | "right") {
  const it = await boxOf(what);
  const all = await boxesOf(controls);
  expect(all.length).toBeGreaterThan(0);
  const gap =
    side === "right"
      ? Math.min(...all.map(({ left }) => left)) - it.right
      : it.left - Math.max(...all.map(({ right }) => right));
  expect(Math.abs(gap - 6), `${gap} px from the message`).toBeLessThan(1);
  for (const one of all) {
    if (it.height < 40) expect(Math.abs(one.middle - it.middle)).toBeLessThan(1);
    else expect(Math.abs(one.bottom - it.bottom)).toBeLessThan(2);
  }
}

for (const width of [1280, 360]) {
  test.describe(`${width} px wide`, () => {
    test.use({ viewport: { width, height: 800 } });

    test("a message's buttons are level with it", async ({ page }) => {
      await page.goto(`/rooms/${room}`);
      for (const name of ["short", "own", "tall", "own tall", "picture"]) {
        await test.step(name, async () => {
          const message = messageOf(page, name);
          const what =
            name === "picture"
              ? message.getByRole("button", { name: "a.png" })
              : message.locator('[data-slot="bubble"]');
          // Pointing at what is under the message shows them as well.
          await message.getByRole("button", { name: /1 reply/ }).hover();
          await expect(actions(message).first().locator("..")).toHaveCSS("opacity", "1");
          await beside(what, actions(message), name.startsWith("own") ? "left" : "right");
          const row = await boxOf(message);
          expect(row.left).toBeGreaterThanOrEqual(0);
          expect(row.right).toBeLessThanOrEqual(width);
        });
      }
      const sideways = await messageOf(page, "tall").evaluate((element) => {
        const list = element.closest(".overflow-y-auto")!;
        return list.scrollWidth - list.clientWidth;
      });
      expect(sideways).toBe(0);
    });

    test("and so they are in a thread", async ({ page }) => {
      await page.goto(`/rooms/${room}`);
      await messageOf(page, "own")
        .getByRole("button", { name: /1 reply/ })
        .click();
      const message = page.locator(`[id="thread-message-${ids.own}"]`);
      await message.hover();
      await expect(message.locator('[data-slot="bubble"]')).toBeInViewport();
      await beside(message.locator('[data-slot="bubble"]'), actions(message), "left");
    });

    test("and so are the boxes to select it by", async ({ page }) => {
      await page.goto(`/rooms/${room}`);
      await messageOf(page, "short").locator('[data-slot="bubble"]').click({ button: "right" });
      await page.getByRole("menuitem", { name: "Select", exact: true }).click();
      for (const name of ["short", "own", "tall", "own tall"]) {
        const message = messageOf(page, name);
        const bubble = message.locator('[data-slot="bubble"]');
        const edge = name.startsWith("own") ? "right" : "left";
        await message.getByRole("checkbox").waitFor();
        // The box is smaller than a button, and stands in the middle of a
        // place as high as one.
        await beside(bubble, message.getByRole("checkbox").locator(".."), edge);
        const under = await boxOf(message.getByRole("button", { name: /1 reply/ }).locator(".."));
        expect(Math.abs((await boxOf(bubble))[edge] - under[edge])).toBeLessThan(1);
      }
    });
  });
}

test("words can be put with a file that was sent without any", async ({ page }) => {
  await page.goto(`/rooms/${room}`);
  const message = messageOf(page, "own picture");
  const picture = message.getByRole("button", { name: "mine.png" });
  const field = message.getByRole("textbox", { name: "Edit this message" });
  const edit = async () => {
    await message.hover();
    await message.getByRole("button", { name: "Edit", exact: true }).click();
    await expect(field).toHaveValue("");
    await expect(picture).toBeVisible();
  };

  // Saving nothing leaves it as it was.
  await edit();
  await field.press("Enter");
  await expect(field).toBeHidden();
  await expect(picture).toBeVisible();
  await expect(message.locator('[data-slot="bubble"]')).toHaveCount(0);

  await edit();
  await field.fill("Kijiji chetu");
  await field.press("Enter");
  await expect(field).toBeHidden();
  await page.reload();
  await expect(message.locator('[data-slot="bubble"]')).toContainText("Kijiji chetu");
  await expect(picture).toBeVisible();
});
