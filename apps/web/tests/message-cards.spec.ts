import { expect, type Page, test } from "@playwright/test";

import { png, wav, webm } from "./media.helpers";
import { sessionOf } from "./people";
import { asFounder } from "./stored-session";

/*
 * What a message holds stays inside it.
 *
 * On a phone the card of an issue was once wider than its message, and lay over
 * the buttons beside it. A message holds more than words — cards, fields,
 * players, files — so this puts one of each in a narrow conversation, from both
 * sides, and looks at what a finger on each button would reach.
 */

const rooms = { theirs: "", ours: "" };
const expected = { theirs: 0, ours: 0 };
const key = `C${Date.now().toString(36).slice(-6)}`.toUpperCase();
const longName = `minutes-${"of-the-meeting-".repeat(8)}`;

test.beforeAll(async ({ playwright, baseURL }) => {
  test.setTimeout(120_000);
  const outside = await playwright.request.newContext({ baseURL: baseURL! });
  const me = asFounder();
  const other = (await sessionOf(baseURL!, "neighbour")).headers;
  type Headers = typeof me;
  const send = async (method: "post" | "put", headers: Headers, path: string, data: unknown) => {
    const response = await outside[method](path, { headers, data });
    const answer = await response.text();
    expect(response.ok(), `${path}: ${answer}`).toBeTruthy();
    return answer ? JSON.parse(answer) : undefined;
  };

  await send("post", me, "/api/projects", { key, name: `Cards ${key}`, visibility: "public" });
  for (const side of ["theirs", "ours"] as const) {
    const by = side === "ours" ? me : other;
    const slug = `cards-${side}-${key.toLowerCase()}`;
    const room = (await send("post", me, "/api/rooms", { slug, name: slug, topic: "" })).id;
    rooms[side] = room;
    await send("post", other, `/api/rooms/${room}/join`, {});
    const say = async (data: object) => {
      expected[side] += 1;
      return (await send("post", by, `/api/rooms/${room}/messages`, data)).id as string;
    };

    const words = await say({ body: "Can someone look at this before the eighteenth, please?" });
    await send("post", me, `/api/projects/${key}/issues`, {
      title: "The form rejects telephone numbers that are written as +255 7xx xxx xxx",
      originChannel: room,
      originEvent: words,
    });
    const short = await say({ body: "ok" });
    await send("post", me, `/api/projects/${key}/issues`, {
      title: "Averyveryverylongwordthatcannotbebrokenanywhereatallinatitle",
      originChannel: room,
      originEvent: short,
    });
    await say({ body: `https://example.org/${"a-long-address-".repeat(8)}` });
    await say({ body: `\`\`\`ts\nconst line = "${"long ".repeat(30)}";\n\`\`\`` });
    await say({ body: `| a | b |\n|---|---|\n| ${"x".repeat(60)} | ${"y".repeat(60)} |` });

    const files = [
      { name: `${longName}.wav`, mimeType: "audio/wav", buffer: wav() },
      { name: `${longName}.webm`, mimeType: "video/webm", buffer: webm() },
      { name: `${longName}.zip`, mimeType: "application/zip", buffer: Buffer.from("PK\x05\x06") },
      { name: `${longName}.txt`, mimeType: "text/plain", buffer: Buffer.from("Habari") },
      { name: "wide.png", mimeType: "image/png", buffer: png([90, 40, 20], 640, 120) },
    ];
    // Each without words, beside its buttons, and one of them with.
    for (const [index, file] of [...files, files[0]!].entries()) {
      const uploaded = await outside.post(`/api/rooms/${room}/attachments`, {
        headers: by,
        multipart: { file },
      });
      expect(uploaded.ok(), await uploaded.text()).toBeTruthy();
      const { id } = await uploaded.json();
      await say({ body: index === files.length ? "Listen" : "", attachmentIds: [id] });
    }
  }

  // A program's message, with everything one may ask.
  const { id } = await send("post", me, "/api/admin/applications", {
    name: `Cards ${key}`,
    purpose: "Asks a question in a channel, for the checks.",
    permissions: ["channel.post"],
  });
  const { credential } = await send("post", me, `/api/admin/applications/${id}/approve`, {
    permissions: ["channel.post"],
    channels: [rooms.theirs],
  });
  const program = { Authorization: `Bearer ${credential.token}` };
  await send("post", program, `/api/rooms/${rooms.theirs}/messages`, {
    body: "Go?",
    clientToken: key,
    actions: [
      { name: "yes", label: "Put it on the community website for all" },
      {
        name: "where",
        label: "Where",
        kind: "select",
        options: [{ value: "a", label: "The community website, and its copy" }],
      },
      { name: "why", label: "Why", kind: "input", placeholder: "In a few words" },
    ],
  });
  expected.theirs += 1;
  await outside.dispose();
});

/** What sticks out of its message, or lies over one of the message's buttons. */
const faults = (page: Page) =>
  page.locator('[data-slot="message"]').evaluateAll((messages) => {
    const found: string[] = [];
    const names = /^(Message actions|Reply in thread|Translate|Edit|Delete message)$/;
    for (const message of messages) {
      const about = (message.textContent ?? "").trim().replace(/\s+/g, " ").slice(0, 40);
      const row = message.getBoundingClientRect();
      if (row.left < 0 || row.right > innerWidth) found.push(`${about}: wider than the screen`);

      // The bubble, and each file: the button, link or card it is shown as.
      const files = message.querySelectorAll("div:has(> audio), a[download], button:has(img)");
      for (const card of [...message.querySelectorAll('[data-slot="bubble"]'), ...files]) {
        const edge = card.getBoundingClientRect();
        if (edge.right > row.right + 1) found.push(`${about}: wider than its message`);
        for (const inside of card.querySelectorAll("*")) {
          // What scrolls or is cut off inside a box is not outside it.
          const box = inside.closest("pre, .truncate") ?? inside;
          const { left, right, width } = box.getBoundingClientRect();
          if (width > 1 && (left < edge.left - 1 || right > edge.right + 1))
            found.push(`${about}: ${box.tagName} is ${Math.round(right - edge.right)} px outside`);
        }
      }

      const buttons = [...message.querySelectorAll<HTMLElement>("button")].filter(
        (button) =>
          button.offsetWidth && names.test(button.getAttribute("aria-label") ?? button.title),
      );
      if (!buttons.length) found.push(`${about}: no buttons`);
      message.scrollIntoView({ block: "center" });
      for (const button of buttons) {
        const { left, top, width, height } = button.getBoundingClientRect();
        for (const share of [0.1, 0.5, 0.9]) {
          const reached = document.elementFromPoint(left + width * share, top + height / 2);
          if (!button.contains(reached))
            found.push(`${about}: "${button.getAttribute("aria-label")}" is under something`);
        }
      }
    }
    return [...new Set(found)];
  });

for (const width of [1280, 360]) {
  for (const side of ["theirs", "ours"] as const) {
    test(`${width} px wide, nothing leaves ${side === "ours" ? "one's own" : "another's"} message`, async ({
      page,
    }) => {
      // Players and a dozen cards take a busy machine a while.
      test.slow();
      await page.setViewportSize({ width, height: 800 });
      await page.goto(`/rooms/${rooms[side]}`);
      await expect(page.locator('[data-slot="message"]')).toHaveCount(expected[side], {
        timeout: 20_000,
      });
      const numbers = page.getByText(new RegExp(`^${key}-\\d+$`));
      await expect(numbers).toHaveCount(2);
      await expect(page.locator("video").first()).toBeAttached();
      await expect.poll(() => faults(page), { timeout: 10_000 }).toEqual([]);

      // An issue's number is one word, on one line.
      const lines = await numbers.evaluateAll((all) =>
        all.map((one) => {
          const range = document.createRange();
          range.selectNodeContents(one);
          return new Set([...range.getClientRects()].map(({ top }) => Math.round(top))).size;
        }),
      );
      expect(lines).toEqual([1, 1]);
    });
  }
}
