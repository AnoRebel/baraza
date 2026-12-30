/**
 * Every screenshot in docs/images, and how each is taken.
 *
 * One entry per image: the guide it belongs to, its file name, and what to do
 * in the application before the picture. A guide refers to an image as
 * images/<guide>/<name>.webp; renaming one here means renaming it there.
 *
 * Shots find things the way a person would — by role and visible name — so a
 * change to the interface that breaks one is also a change somebody reading
 * the guide would notice.
 */
import { createRequire } from "node:module";
import { join } from "node:path";

import type { Locator, Page } from "@playwright/test";

import type { Studio } from "./docs-screenshots";

export interface Shot {
  guide: string;
  name: string;
  take(studio: Studio): Promise<Buffer>;
}

interface OpenOptions {
  phone?: boolean;
  dark?: boolean;
  permissions?: string[];
  /** On the second server, as somebody seeded there. */
  elsewhere?: boolean;
}

/** A page signed in as somebody (or nobody), opened at a path and settled. */
async function open(studio: Studio, user: string | null, path: string, options: OpenOptions = {}) {
  const context = await studio.as(user, options);
  const page = await context.newPage();
  await page.goto(path);
  await settle(page);
  return page;
}

/** Waits for the page to stop loading, and hides what a still picture should not show. */
async function settle(page: Page) {
  await page.waitForLoadState("networkidle").catch(() => {});
  // Said rather than passed over: on a busy machine it may be the page itself
  // that is still coming.
  await page
    .waitForFunction(() => !document.querySelector(".animate-pulse"), undefined, {
      timeout: 20_000,
    })
    .catch(() => console.warn(`  still loading, or pulsing: ${page.url()}`));
  await page.addStyleTag({ content: "* { caret-color: transparent !important; }" });
  await page.waitForTimeout(400);
  // A dialog still fading in is a dialog half there.
  await page
    .waitForFunction(
      () => document.getAnimations().every((animation) => animation.playState !== "running"),
      undefined,
      { timeout: 3000 },
    )
    .catch(() => {});
  await page.waitForTimeout(300);
  // The servers' real names, swapped for the ones the guides use.
  await page.evaluate(() => (window as unknown as { __disguise?: () => void }).__disguise?.());
}

const room = (studio: Studio, slug: string) => `/rooms/${studio.seeded.rooms[slug]}`;

/** The section of a page under a heading. */
function section(page: Page, heading: string): Locator {
  return page
    .locator("section")
    .filter({ has: page.getByRole("heading", { name: heading, exact: true }) })
    .first();
}

/**
 * Part of the page, with a margin of the page around it so the crop does not
 * cut through a border. Something taller than the window is shown from its
 * top, as far as the window reaches.
 */
async function region(page: Page, target: Locator, margin = 16): Promise<Buffer> {
  await target.evaluate((element) => element.scrollIntoView({ block: "start" }));
  await page.waitForTimeout(300);
  const box = await target.boundingBox();
  const viewport = page.viewportSize()!;
  if (!box) throw new Error("nothing to photograph");
  const x = Math.max(0, box.x - margin);
  const y = Math.max(0, box.y - margin);
  const right = Math.min(viewport.width, box.x + box.width + margin);
  const bottom = Math.min(viewport.height, box.y + box.height + margin);
  return page.screenshot({ clip: { x, y, width: right - x, height: bottom - y } });
}

/** The whole window. */
const window = (page: Page) => page.screenshot();

/** An API request as one of the seeded people, for what a shot sets up off screen. */
function as(studio: Studio, who: string, method: string, path: string, body?: unknown) {
  return request(studio.base, studio.seeded.people[who]!.token, who, method, path, body);
}

/** The same, on the second server. */
function elsewhere(studio: Studio, who: string, method: string, path: string, body?: unknown) {
  const { base, seeded } = studio.elsewhere;
  return request(base, seeded.people[who]!.token, who, method, path, body);
}

async function request(
  base: string,
  token: string,
  who: string,
  method: string,
  path: string,
  body?: unknown,
) {
  const response = await fetch(new URL(path, base), {
    method,
    headers: {
      Authorization: `Bearer ${token}`,
      ...(body === undefined ? {} : { "Content-Type": "application/json" }),
    },
    body: body === undefined ? undefined : JSON.stringify(body),
  });
  const text = await response.text();
  if (!response.ok) throw new Error(`${who}: ${method} ${path} → ${response.status} ${text}`);
  return (text ? JSON.parse(text) : {}) as Record<string, unknown>;
}

const media = { permissions: ["microphone", "camera"] };

const PUBLIC = "https://community.example";

/**
 * The servers' answers with the address the guides use, for a picture of a code:
 * the page's words are swapped as they are drawn, and what a code holds is not.
 */
async function publicly(studio: Studio, page: Page) {
  await page.route(/\/api\/(server|rooms\/[^/]+\/invitations)$/, async (route) => {
    const answer = await route.fetch();
    const body = (await answer.text())
      .replaceAll(`http://${studio.host}`, PUBLIC)
      .replaceAll(studio.host, new URL(PUBLIC).host);
    await route.fulfill({ response: answer, body });
  });
}

const { encode } = createRequire(join(import.meta.dirname, "../../../packages/ui/package.json"))(
  "uqr",
) as { encode: (text: string, options: { ecc: "M"; border: number }) => { data: boolean[][] } };

/** A camera that looks at a notice with a code on it, lying on a table. */
async function lookingAtANotice(page: Page) {
  await page.addInitScript(
    (code) => {
      MediaDevices.prototype.getUserMedia = async () => {
        const canvas = document.createElement("canvas");
        canvas.width = canvas.height = 720;
        const context = canvas.getContext("2d")!;
        const draw = () => {
          context.resetTransform();
          const wood = context.createLinearGradient(0, 0, 720, 720);
          wood.addColorStop(0, "#8a5a34");
          wood.addColorStop(1, "#5f3b20");
          context.fillStyle = wood;
          context.fillRect(0, 0, 720, 720);
          context.translate(360, 370);
          context.rotate(-0.09);
          context.shadowColor = "rgb(0 0 0 / 0.45)";
          context.shadowBlur = 30;
          context.fillStyle = "#fffaf0";
          context.fillRect(-215, -285, 430, 570);
          context.shadowColor = "transparent";
          context.fillStyle = "#7c2d12";
          context.textAlign = "center";
          context.font = "700 40px system-ui";
          context.fillText("Karibu!", 0, -215);
          context.font = "500 24px system-ui";
          context.fillText("Dar Devs monthly meetup", 0, 250);
          const size = Math.floor(370 / code.length);
          const edge = (code.length * size) / 2;
          context.fillStyle = "#1c1917";
          code.forEach((row, y) =>
            row.forEach((dark, x) => {
              if (dark)
                context.fillRect(x * size - edge, y * size - edge + 10, size + 0.6, size + 0.6);
            }),
          );
        };
        draw();
        setInterval(draw, 100);
        return canvas.captureStream(10);
      };
    },
    encode(`${PUBLIC}/invite/`, { ecc: "M", border: 0 }).data,
  );
  // What reads a code never arrives, or it would be read before the picture.
  await page.route(/\.wasm$/, () => {});
}

/*
 * The community website, shared with the Arusha group's server: what the
 * projects guide's last screens show. Each step makes sure of the ones before
 * it, so any of those screens can be taken alone.
 */

/** The community website as the second server knows it. */
const copy = (studio: Studio) => `WEB@${studio.host.split(":")[0]}`;

/** Asks again until it holds, for what arrives from the other server a moment later. */
async function eventually(what: string, check: () => Promise<boolean>) {
  for (let tries = 0; tries < 90; tries++) {
    if (await check().catch(() => false)) return;
    await Bun.sleep(1000);
  }
  throw new Error(`${what} never happened`);
}

/** Both servers federating, and the website open to other servers. */
async function shared(studio: Studio) {
  for (const key of ["federation.enabled", "federation.allow_private_addresses"]) {
    await as(studio, "neema", "PUT", `/api/admin/settings/${key}`, { value: "true" });
    await elsewhere(studio, "imani", "PUT", `/api/admin/settings/${key}`, { value: "true" });
  }
  await as(studio, "neema", "PUT", "/api/projects/WEB/federation", { federated: true });
}

/** The website added to the second server, and arrived there. */
async function added(studio: Studio) {
  await shared(studio);
  const key = encodeURIComponent(copy(studio));
  const there = () => elsewhere(studio, "imani", "GET", `/api/projects/${key}`).then(() => true);
  if (await there().catch(() => false)) return;
  const project = await as(studio, "neema", "GET", "/api/projects/WEB");
  await elsewhere(studio, "imani", "POST", "/api/projects-elsewhere/follow", {
    server: `http://${studio.host}`,
    project: project.id,
    name: project.name,
  });
  await eventually("the website arriving on the second server", there);
}

/** Imani a member of the website, let in after asking from her own server. */
async function joined(studio: Studio) {
  await added(studio);
  const key = encodeURIComponent(copy(studio));
  // Asked already, or already a member: either is where this wants to be.
  await elsewhere(studio, "imani", "POST", `/api/projects/${key}/join`).catch(() => {});
  const address = encodeURIComponent(`imani@${studio.elsewhere.host.split(":")[0]}`);
  await eventually("Imani's request reaching the website's home", () =>
    as(studio, "neema", "GET", "/api/projects/WEB/join-requests").then((asked) =>
      JSON.stringify(asked).includes("imani@"),
    ),
  ).catch(() => {});
  await as(studio, "neema", "POST", `/api/projects/WEB/join-requests/${address}`).catch(() => {});
}

/*
 * A call in #general: Neema starts it, Juma and Zawadi join by voice, and the
 * three are connected by the time this returns.
 */
async function callInGeneral(studio: Studio) {
  // An earlier shot's call ends once the server notices its people gone,
  // within about fifteen seconds; each shot starts its own.
  for (let tries = 0; tries < 60; tries++) {
    const now = await fetch(
      new URL(`/api/rooms/${studio.seeded.rooms.general}/call`, studio.base),
      {
        headers: { Authorization: `Bearer ${studio.seeded.people.neema!.token}` },
      },
    );
    const call = now.ok ? ((await now.json()) as { participants?: unknown[] } | null) : null;
    if (!call?.participants?.length) break;
    await Bun.sleep(1000);
  }
  const host = await open(studio, "neema", room(studio, "general"), media);
  await host.getByRole("button", { name: "Start a call" }).click();
  for (const who of ["juma", "zawadi"]) {
    const guest = await open(studio, who, room(studio, "general"), media);
    await guest
      .locator("[data-call-banner]")
      .getByRole("button", { name: "Join", exact: true })
      .click();
  }
  await host.locator("[data-call-window] li").nth(2).waitFor();
  await host.waitForTimeout(2500);
  return host;
}

/**
 * What the organisers shared about the November meetup: pictures drawn by a
 * browser and documents made here, so that a list of files has something in it.
 *
 * Shared by the shots that need it, which come after every other because it
 * shows in the sidebar and the notifications of the rest.
 */
async function sharedByOrganisers(studio: Studio) {
  const room = studio.seeded.rooms.organisers!;
  const said = await as(studio, "neema", "GET", `/api/rooms/${room}/messages`);
  if (JSON.stringify(said).includes("november-poster.png")) return;

  const page = await studio.browser.newPage({ viewport: { width: 960, height: 720 } });
  const draw = async (background: string, body: string) => {
    await page.setContent(
      `<body style="margin:0;height:720px;display:grid;place-items:center;color:#fff;
        font:700 72px system-ui;text-align:center;background:${background}">${body}</body>`,
    );
    return page.screenshot();
  };
  const sun = (colour: string) =>
    `<div style="width:220px;height:220px;border-radius:50%;background:${colour}"></div>`;
  const hills = "linear-gradient(#fde68a 0 55%, #15803d 55% 75%, #14532d 75%)";
  const sea = "linear-gradient(#fb923c 0 50%, #0e7490 50%)";
  const pdf = (pages: number) =>
    Buffer.from(`%PDF-1.4\n${"% The meetup\n".repeat(pages * 9000)}%%EOF\n`);
  const files: [string, string, string, Buffer][] = [
    ["rehema", "What we paid in October", "october-receipts.pdf", pdf(3)],
    ["daudi", "The way in from the road", "venue-gate.png", await draw(hills, sun("#f59e0b"))],
    ["neema", "The venue's agreement, signed", "venue-agreement.pdf", pdf(6)],
    ["neema", "From the terrace", "terrace-evening.png", await draw(sea, sun("#fef3c7"))],
    ["rehema", "Badges, first try", "badge-draft.png", await draw("#1e3a8a", "KARIBU")],
    [
      "neema",
      "The poster for November",
      "november-poster.png",
      await draw(
        "linear-gradient(135deg,#7c2d12,#be185d)",
        "<div>November<br>meetup<br><small>Mwenge, Dar</small></div>",
      ),
    ],
  ];
  await page.close();
  for (const [who, body, name, data] of files) {
    const form = new FormData();
    const type = name.endsWith(".pdf") ? "application/pdf" : "image/png";
    form.append("file", new Blob([new Uint8Array(data)], { type }), name);
    const uploaded = await fetch(new URL(`/api/rooms/${room}/attachments`, studio.base), {
      method: "POST",
      headers: { Authorization: `Bearer ${studio.seeded.people[who]!.token}` },
      body: form,
    });
    if (!uploaded.ok) throw new Error(`uploading ${name}: ${await uploaded.text()}`);
    const { id } = (await uploaded.json()) as { id: string };
    await as(studio, who, "POST", `/api/rooms/${room}/messages`, {
      body,
      attachmentIds: [id],
      clientToken: `docs-files-${name}`,
    });
  }
}

/** The call window, large. */
async function expanded(page: Page) {
  await page.keyboard.press("Shift+F");
  await settle(page);
}

export const shots: Shot[] = [
  /* ----------------------------------------------------------- using-baraza */
  {
    guide: "using-baraza",
    name: "sign-in",
    async take(studio) {
      const page = await open(studio, null, "/signin");
      return window(page);
    },
  },
  {
    guide: "using-baraza",
    name: "sessions",
    async take(studio) {
      const page = await open(studio, "neema", "/settings?tab=security");
      return region(page, section(page, "Signed-in devices"));
    },
  },
  {
    guide: "using-baraza",
    name: "channel",
    async take(studio) {
      return window(await open(studio, "neema", room(studio, "golang")));
    },
  },
  {
    guide: "using-baraza",
    name: "channel-settings",
    async take(studio) {
      const page = await open(studio, "neema", room(studio, "general"));
      await page.getByRole("button", { name: "Channel settings" }).click();
      await settle(page);
      return window(page);
    },
  },
  {
    guide: "using-baraza",
    name: "direct-message",
    async take(studio) {
      return window(await open(studio, "neema", `/rooms/${studio.seeded.direct}`));
    },
  },
  {
    guide: "using-baraza",
    name: "thread",
    async take(studio) {
      const page = await open(studio, "neema", room(studio, "golang"));
      await page.getByRole("button", { name: "4 replies" }).first().click();
      await settle(page);
      return window(page);
    },
  },
  {
    guide: "using-baraza",
    name: "message-menu",
    async take(studio) {
      const page = await open(studio, "neema", room(studio, "general"));
      await page.getByText("Reminder: the October meetup").click({ button: "right" });
      await page.getByRole("menu").waitFor();
      await page.waitForTimeout(400);
      return window(page);
    },
  },
  {
    guide: "using-baraza",
    name: "program-messages",
    async take(studio) {
      const page = await open(studio, "zawadi", room(studio, "nuxt"));
      return window(page);
    },
  },
  {
    guide: "using-baraza",
    name: "files",
    async take(studio) {
      const page = await open(studio, "juma", room(studio, "general"));
      await page.getByText("The poster for the 18th").scrollIntoViewIfNeeded();
      await page
        .getByRole("img", { name: /october-meetup/ })
        .first()
        .waitFor()
        .catch(() => {});
      await settle(page);
      return window(page);
    },
  },
  {
    guide: "using-baraza",
    name: "status",
    async take(studio) {
      const page = await open(studio, "neema", "/settings?tab=profile");
      return region(page, section(page, "Status"));
    },
  },
  {
    guide: "using-baraza",
    name: "privacy",
    async take(studio) {
      const page = await open(studio, "neema", "/settings?tab=privacy");
      return region(page, section(page, "Privacy"));
    },
  },
  {
    guide: "using-baraza",
    name: "location",
    async take(studio) {
      const page = await open(studio, "neema", "/settings?tab=profile");
      return region(page, section(page, "Location"));
    },
  },
  {
    guide: "using-baraza",
    name: "notifications",
    async take(studio) {
      const page = await open(studio, "neema", room(studio, "announcements"));
      await page.getByRole("button", { name: /^Notifications/ }).click();
      await settle(page);
      return window(page);
    },
  },
  {
    guide: "using-baraza",
    name: "search",
    async take(studio) {
      const page = await open(studio, "neema", room(studio, "general"));
      await page
        .getByRole("button", { name: /^Search/ })
        .first()
        .click();
      await page.getByPlaceholder("Search channels, people and messages").fill("meetup");
      await settle(page);
      return window(page);
    },
  },
  {
    guide: "using-baraza",
    name: "call",
    async take(studio) {
      const permissions = ["microphone", "camera"];
      const host = await open(studio, "neema", room(studio, "general"), { permissions });
      // By voice: a fake camera's test pattern says nothing about the call.
      await host.getByRole("button", { name: "Start a call" }).click();
      const guest = await open(studio, "juma", room(studio, "general"), { permissions });
      await guest.getByRole("button", { name: "Join", exact: true }).click();
      await host.waitForTimeout(4000);
      await settle(host);
      return window(host);
    },
  },
  {
    guide: "using-baraza",
    name: "call-presenting",
    async take(studio) {
      const host = await callInGeneral(studio);
      await expanded(host);
      // The fake capture device's test pattern stands in for a screen.
      await host.getByRole("button", { name: "Share your screen" }).click();
      await host.getByText("You are presenting").first().waitFor();
      await as(studio, "juma", "PUT", `/api/rooms/${studio.seeded.rooms.general}/call/hand`);
      await as(studio, "zawadi", "PUT", `/api/rooms/${studio.seeded.rooms.general}/call/hand`);
      await host.getByText("Hands up: 2").first().waitFor();
      await as(studio, "juma", "POST", `/api/rooms/${studio.seeded.rooms.general}/call/reactions`, {
        kind: "clap",
      });
      await host.waitForTimeout(600);
      return window(host);
    },
  },
  {
    guide: "using-baraza",
    name: "call-recording",
    async take(studio) {
      const host = await callInGeneral(studio);
      await host.getByRole("button", { name: "Record the call" }).click();
      await host.getByText("You are recording this call").first().waitFor();
      await settle(host);
      return region(host, host.locator("[data-call-window] [role=region]").first());
    },
  },
  {
    guide: "using-baraza",
    name: "call-links",
    async take(studio) {
      const host = await callInGeneral(studio);
      await as(studio, "neema", "POST", `/api/rooms/${studio.seeded.rooms.general}/call/links`, {
        label: "Speakers' green room",
        lobby: true,
        passcode: "",
        expiresInHours: 24,
        maxUses: 10,
      });
      await expanded(host);
      await host.getByRole("button", { name: "Links to this call" }).click();
      await host.getByLabel("Label (optional)").fill("Guests from DevFest Arusha");
      await host.getByText("Let people without an account join").click();
      await settle(host);
      return window(host);
    },
  },
  {
    guide: "using-baraza",
    name: "call-guest",
    async take(studio) {
      await callInGeneral(studio);
      const link = await as(
        studio,
        "neema",
        "POST",
        `/api/rooms/${studio.seeded.rooms.general}/call/links`,
        { label: "Guest speaker", lobby: true, guests: true, passcode: "", expiresInHours: 24 },
      );
      const url = String(link.url ?? `/call/${String(link.secret)}`);
      const page = await open(studio, null, new URL(url, studio.base).pathname, media);
      return window(page);
    },
  },
  {
    guide: "using-baraza",
    name: "events",
    async take(studio) {
      return window(await open(studio, "juma", "/events"));
    },
  },
  {
    guide: "using-baraza",
    name: "events-month",
    async take(studio) {
      return window(await open(studio, "juma", "/events?view=month"));
    },
  },
  {
    guide: "using-baraza",
    name: "events-week",
    async take(studio) {
      const page = await open(studio, "juma", "/events?view=week");
      // On to the week the meetup is in, which may be the next.
      for (let step = 0; step < 2; step++) {
        if (await page.getByText("Dar Devs monthly meetup").count()) break;
        await page.getByRole("button", { name: "Next" }).click();
        await settle(page);
      }
      return window(page);
    },
  },
  {
    guide: "using-baraza",
    name: "event",
    async take(studio) {
      return window(await open(studio, "juma", `/events/${studio.seeded.event}`));
    },
  },
  {
    guide: "using-baraza",
    name: "automatic-replies",
    async take(studio) {
      const page = await open(studio, "rehema", "/settings?tab=profile");
      return region(page, page.locator("[data-automatic-replies]"));
    },
  },
  {
    guide: "using-baraza",
    name: "automatic-reply-mark",
    async take(studio) {
      const page = await open(studio, "rehema", room(studio, "general"));
      const mark = page.getByText("Automatic reply on").first();
      await mark.waitFor();
      const box = (await mark.boundingBox())!;
      return page.screenshot({ clip: { x: 0, y: box.y - 72, width: 240, height: 120 } });
    },
  },
  {
    guide: "using-baraza",
    name: "translation-settings",
    async take(studio) {
      const page = await open(studio, "juma", "/settings?tab=more");
      return region(page, page.locator("#translation"));
    },
  },
  {
    guide: "using-baraza",
    name: "translation",
    async take(studio) {
      const page = await open(studio, "juma", room(studio, "general"));
      const message = page.locator(`[data-message-id="${studio.seeded.messages.swahili}"]`).first();
      await message.scrollIntoViewIfNeeded();
      await message.hover();
      await message.getByRole("button", { name: "Translate", exact: true }).click();
      await page.getByText("Welcome, Amani!").first().waitFor();
      await message.hover();
      await settle(page);
      return window(page);
    },
  },
  {
    guide: "using-baraza",
    name: "api-tokens",
    async take(studio) {
      const page = await open(studio, "neema", "/settings?tab=security");
      return region(page, page.locator("[data-api-tokens]"));
    },
  },
  {
    guide: "using-baraza",
    name: "scheduled",
    async take(studio) {
      const page = await open(studio, "neema", room(studio, "general"));
      await page
        .getByRole("button", { name: /Scheduled messages/ })
        .first()
        .click();
      await settle(page);
      return window(page);
    },
  },
  {
    guide: "using-baraza",
    name: "transfer-offer",
    async take(studio) {
      const direct = `/rooms/${studio.seeded.direct}`;
      const receiver = await open(studio, "amani", direct);
      const sender = await open(studio, "neema", direct);
      await sender.getByRole("button", { name: "Attach", exact: true }).first().click();
      const chooser = sender.waitForEvent("filechooser");
      await sender.getByText("Send directly…").click();
      await (
        await chooser
      ).setFiles({
        name: "venue-walkthrough.mov",
        mimeType: "video/quicktime",
        buffer: Buffer.alloc(3 * 1024 * 1024, 1),
      });
      await receiver.getByRole("button", { name: "Accept" }).waitFor();
      await settle(receiver);
      return window(receiver);
    },
  },
  {
    guide: "using-baraza",
    name: "appearance",
    async take(studio) {
      const page = await open(studio, "neema", "/settings?tab=appearance");
      return region(page, section(page, "Appearance"));
    },
  },
  {
    guide: "using-baraza",
    name: "dark",
    async take(studio) {
      return window(await open(studio, "neema", room(studio, "golang"), { dark: true }));
    },
  },
  {
    guide: "using-baraza",
    name: "picture",
    async take(studio) {
      const page = await open(studio, "neema", "/settings?tab=profile");
      // A picture drawn by the page itself, as somebody's photograph would be.
      const photograph = await page.evaluate(async () => {
        const canvas = document.createElement("canvas");
        canvas.width = 1200;
        canvas.height = 800;
        const draw = canvas.getContext("2d")!;
        const sky = draw.createLinearGradient(0, 0, 0, 800);
        sky.addColorStop(0, "#0e7490");
        sky.addColorStop(1, "#fbbf24");
        draw.fillStyle = sky;
        draw.fillRect(0, 0, 1200, 800);
        draw.fillStyle = "#7c2d12";
        draw.beginPath();
        draw.arc(600, 330, 150, 0, Math.PI * 2);
        draw.fill();
        draw.fillRect(420, 500, 360, 300);
        const blob = await new Promise<Blob>((done) =>
          canvas.toBlob((made) => done(made!), "image/jpeg", 0.9),
        );
        const bytes = new Uint8Array(await blob.arrayBuffer());
        return Array.from(bytes);
      });
      await page
        .locator('input[type="file"]')
        .first()
        .setInputFiles({
          name: "neema.jpg",
          mimeType: "image/jpeg",
          buffer: Buffer.from(photograph),
        });
      await page.getByRole("dialog", { name: "Frame your picture" }).waitFor();
      await page.getByRole("slider", { name: "Zoom" }).fill("1.6");
      await settle(page);
      return window(page);
    },
  },
  {
    guide: "using-baraza",
    name: "appearance-dialog",
    async take(studio) {
      const page = await open(studio, "neema", room(studio, "golang"));
      await page.getByRole("button", { name: "Appearance" }).click();
      await page.getByRole("menuitem", { name: "More colours and materials…" }).click();
      await settle(page);
      return window(page);
    },
  },
  ...(
    [
      ["refraction", false],
      ["tactile", false],
      ["signal", true],
    ] as const
  ).map(([material, dark]): Shot => ({
    guide: "using-baraza",
    name: `material-${material}`,
    async take(studio) {
      // Chosen on the account, as a person choosing it would: the server's
      // copy is what the page settles on.
      await as(studio, "neema", "PUT", "/api/me/preferences/appearance", {
        palette: material,
        mode: "",
        accent: "",
      });
      try {
        return window(await open(studio, "neema", room(studio, "golang"), { dark }));
      } finally {
        await as(studio, "neema", "PUT", "/api/me/preferences/appearance", {
          palette: "",
          mode: "",
          accent: "",
        });
      }
    },
  })),
  {
    guide: "using-baraza",
    name: "shortcuts",
    async take(studio) {
      const page = await open(studio, "neema", room(studio, "general"));
      await page.keyboard.press("?");
      await settle(page);
      return window(page);
    },
  },
  {
    guide: "using-baraza",
    name: "phone",
    async take(studio) {
      return window(await open(studio, "zawadi", room(studio, "nuxt"), { phone: true }));
    },
  },

  /* ------------------------------------------------------------ projects */
  {
    guide: "projects",
    name: "projects",
    async take(studio) {
      return window(await open(studio, "neema", "/projects"));
    },
  },
  {
    guide: "projects",
    name: "issues",
    async take(studio) {
      return window(await open(studio, "neema", "/projects/WEB"));
    },
  },
  {
    guide: "projects",
    name: "issue",
    async take(studio) {
      return window(await open(studio, "zawadi", "/issues/WEB-2"));
    },
  },
  {
    guide: "projects",
    name: "board",
    async take(studio) {
      const page = await open(studio, "neema", "/projects/WEB/board");
      // The sidebar away, so all four columns fit.
      await page.keyboard.press("[");
      await settle(page);
      return window(page);
    },
  },
  {
    guide: "projects",
    name: "message-to-issue",
    async take(studio) {
      const page = await open(studio, "neema", room(studio, "general"));
      await page.getByText("Is there a list of who is speaking").click({ button: "right" });
      await page.getByRole("menuitem", { name: "Create an issue from this" }).click();
      await settle(page);
      return window(page);
    },
  },
  {
    guide: "projects",
    name: "search",
    async take(studio) {
      const page = await open(studio, "neema", "/issues/search");
      await page.getByLabel("Words").fill("page");
      await page.getByRole("button", { name: "Search", exact: true }).click();
      await settle(page);
      return window(page);
    },
  },
  {
    guide: "projects",
    name: "views",
    async take(studio) {
      const page = await open(studio, "neema", "/projects/WEB");
      await page.getByRole("button", { name: "Views", exact: true }).click();
      await settle(page);
      return window(page);
    },
  },
  {
    guide: "projects",
    name: "bulk",
    async take(studio) {
      const page = await open(studio, "neema", "/projects/WEB");
      const boxes = page.getByRole("checkbox");
      for (const index of [1, 3, 4]) await boxes.nth(index).check();
      await settle(page);
      return window(page);
    },
  },
  {
    guide: "projects",
    name: "cycles",
    async take(studio) {
      return window(await open(studio, "neema", "/projects/WEB/cycles"));
    },
  },
  {
    guide: "projects",
    name: "milestones",
    async take(studio) {
      return window(await open(studio, "neema", "/projects/WEB/milestones"));
    },
  },
  {
    guide: "projects",
    name: "progress",
    async take(studio) {
      return window(await open(studio, "neema", "/projects/WEB/progress"));
    },
  },
  {
    guide: "projects",
    name: "settings",
    async take(studio) {
      return window(await open(studio, "neema", "/projects/WEB/settings"));
    },
  },
  {
    guide: "projects",
    name: "sharing",
    async take(studio) {
      // Federation on just for this, and back off after, so the other
      // screens show the server as the seed left it.
      await as(studio, "neema", "PUT", "/api/admin/settings/federation.enabled", {
        value: "true",
      });
      await as(studio, "neema", "PUT", "/api/projects/WEB/federation", { federated: true });
      await as(studio, "neema", "PUT", "/api/projects/WEB/members/kofi@accra.dev.example", {
        role: "member",
      });
      try {
        // The members, one of them from elsewhere, down to the switch below.
        const page = await open(studio, "neema", "/projects/WEB/settings");
        const members = page.locator("section", { has: page.locator("#members-heading") });
        const sharing = page.locator("section", { has: page.locator("#federation-heading") });
        // Scrolled to the switch's end, which leaves the members' heading
        // clear of the tabs that stay at the top of the page.
        await sharing.evaluate((element) => element.scrollIntoView({ block: "end" }));
        await page.waitForTimeout(300);
        const top = (await members.boundingBox())!;
        const bottom = (await sharing.boundingBox())!;
        return await page.screenshot({
          clip: {
            x: Math.max(0, top.x - 16),
            y: Math.max(0, top.y - 16),
            width: top.width + 32,
            height:
              Math.min(page.viewportSize()!.height, bottom.y + bottom.height + 16) -
              Math.max(0, top.y - 16),
          },
        });
      } finally {
        await as(studio, "neema", "DELETE", "/api/projects/WEB/members/kofi@accra.dev.example");
        await as(studio, "neema", "PUT", "/api/projects/WEB/federation", { federated: false });
        await as(studio, "neema", "PUT", "/api/admin/settings/federation.enabled", {
          value: "false",
        });
      }
    },
  },

  /* ------------------------------------------------------------ projects */
  // The screens of a project shared between two servers are last of all: the
  // last of them stops the first server answering for a moment.

  /* ----------------------------------------------------------- directory */
  {
    guide: "directory",
    name: "profile",
    async take(studio) {
      return window(await open(studio, "amani", "/directory/profile"));
    },
  },
  {
    guide: "directory",
    name: "search",
    async take(studio) {
      const page = await open(studio, "baraka", "/directory");
      await page.getByLabel("Skill").fill("Flutter");
      await page.getByRole("button", { name: "Search", exact: true }).click();
      await settle(page);
      return window(page);
    },
  },
  {
    guide: "directory",
    name: "person",
    async take(studio) {
      return window(await open(studio, "baraka", "/directory/people/amani"));
    },
  },
  {
    guide: "directory",
    name: "enquiries",
    async take(studio) {
      return window(await open(studio, "daudi", "/directory/enquiries"));
    },
  },
  {
    guide: "directory",
    name: "engagement",
    async take(studio) {
      const page = await open(
        studio,
        "amani",
        `/directory/engagements/${studio.seeded.engagement}`,
      );
      await page
        .getByRole("tab", { name: "Proposal" })
        .click()
        .catch(() => {});
      await settle(page);
      return window(page);
    },
  },
  {
    guide: "directory",
    name: "company",
    async take(studio) {
      return window(await open(studio, "zawadi", "/directory/companies/kilele-labs"));
    },
  },
  {
    guide: "directory",
    name: "review",
    async take(studio) {
      return window(await open(studio, "neema", "/directory/review"));
    },
  },

  /* ---------------------------------------- moving-from-telegram-and-whatsapp */
  {
    guide: "moving-from-telegram-and-whatsapp",
    name: "registration",
    async take(studio) {
      const page = await open(studio, "neema", "/admin");
      return region(page, section(page, "Who may join"));
    },
  },
  {
    guide: "moving-from-telegram-and-whatsapp",
    name: "invitations",
    async take(studio) {
      const page = await open(studio, "neema", "/people");
      return region(page, section(page, "Invitations"));
    },
  },
  {
    guide: "moving-from-telegram-and-whatsapp",
    name: "channels",
    async take(studio) {
      const page = await open(studio, "rehema", room(studio, "announcements"));
      return window(page);
    },
  },

  /* ------------------------------------------------------------- hosting */
  {
    guide: "hosting",
    name: "server-settings",
    async take(studio) {
      const page = await open(studio, "neema", "/admin");
      // The server notes how many are connected every fifteen seconds.
      await page.waitForTimeout(16_000);
      await page.reload();
      await settle(page);
      return window(page);
    },
  },
  {
    guide: "hosting",
    name: "configuration",
    async take(studio) {
      const page = await open(studio, "neema", "/admin");
      return region(page, section(page, "How this server was started"));
    },
  },
  {
    guide: "hosting",
    name: "federation",
    async take(studio) {
      const page = await open(studio, "neema", "/admin");
      return region(page, section(page, "Other barazas"));
    },
  },
  {
    guide: "hosting",
    name: "backups",
    async take(studio) {
      const page = await open(studio, "neema", "/backups");
      return window(page);
    },
  },
  {
    guide: "hosting",
    name: "roles",
    async take(studio) {
      return window(await open(studio, "neema", "/roles"));
    },
  },
  {
    guide: "hosting",
    name: "audit",
    async take(studio) {
      return window(await open(studio, "neema", "/audit"));
    },
  },

  /* --------------------------------------------------------- integrating */
  {
    guide: "integrating",
    name: "installed-applications",
    async take(studio) {
      const page = await open(studio, "zawadi", "/integrations");
      return region(page, section(page, "Installed applications"));
    },
  },
  {
    guide: "integrating",
    name: "api-reference",
    async take(studio) {
      return window(await open(studio, "neema", "/help/api"));
    },
  },

  /* --------------------------------------------------- webhooks-and-apps */
  {
    guide: "webhooks-and-apps",
    name: "outgoing",
    async take(studio) {
      const page = await open(studio, "neema", "/integrations");
      return region(page, section(page, "Outgoing webhooks"));
    },
  },
  {
    guide: "webhooks-and-apps",
    name: "deliveries",
    async take(studio) {
      const page = await open(studio, "neema", "/integrations");
      const outgoing = section(page, "Outgoing webhooks");
      await outgoing.getByText("Delivery history").click();
      await settle(page);
      return region(page, outgoing.locator("li").filter({ hasText: "Meetup bot" }).first());
    },
  },
  {
    guide: "webhooks-and-apps",
    name: "incoming",
    async take(studio) {
      const page = await open(studio, "neema", "/integrations");
      const incoming = section(page, "Incoming webhooks");
      await incoming.getByRole("combobox").click();
      await page.getByRole("option", { name: /nuxt/ }).click();
      await settle(page);
      return region(page, incoming);
    },
  },
  {
    guide: "webhooks-and-apps",
    name: "applications",
    async take(studio) {
      return window(await open(studio, "neema", "/applications"));
    },
  },
  /* ------------------------------------------- projects, on another server */
  {
    guide: "projects",
    name: "add-from-another-server",
    async take(studio) {
      await shared(studio);
      const page = await open(studio, "imani", "/projects", { elsewhere: true });
      await page.getByRole("button", { name: "Add from another baraza" }).click();
      await page.getByLabel("Baraza", { exact: true }).fill(`http://${studio.host}`);
      await page.getByRole("button", { name: "Look" }).click();
      await page
        .getByRole("button", { name: "Add Community website to this baraza" })
        .waitFor({ timeout: 30_000 });
      await settle(page);
      return region(page, page.getByRole("region", { name: "Add from another baraza" }));
    },
  },
  {
    guide: "projects",
    name: "added-project",
    async take(studio) {
      await added(studio);
      const page = await open(studio, "imani", `/projects/${copy(studio)}/board`, {
        elsewhere: true,
      });
      await page.getByRole("button", { name: "Ask to join" }).waitFor();
      await settle(page);
      return window(page);
    },
  },
  {
    guide: "projects",
    name: "waiting-to-join",
    async take(studio) {
      await added(studio);
      await elsewhere(
        studio,
        "imani",
        "POST",
        `/api/projects/${encodeURIComponent(copy(studio))}/join`,
      ).catch(() => {});
      await eventually("Imani's request reaching the website's home", () =>
        as(studio, "neema", "GET", "/api/projects/WEB/join-requests").then((asked) =>
          JSON.stringify(asked).includes("imani@"),
        ),
      );
      const page = await open(studio, "neema", "/projects/WEB/settings");
      return region(page, page.getByRole("region", { name: "Waiting to join" }));
    },
  },
  {
    guide: "projects",
    name: "home-silent",
    async take(studio) {
      await joined(studio);
      const key = copy(studio);
      const card = new RegExp(
        `^Move ${key.replace(/[.*+?^${}()|[\]\\@]/g, "\\$&")}-\\d+, now in To do$`,
      );
      const page = await open(studio, "imani", `/projects/${key}/board`, { elsewhere: true });
      // Her membership arrives from the home a moment after she is let in.
      await eventually("Imani being able to work in the website", async () => {
        await page.reload();
        return page
          .getByRole("button", { name: card })
          .first()
          .waitFor({ timeout: 3000 })
          .then(() => true);
      });
      return studio.silence(async () => {
        await page.getByRole("button", { name: card }).first().focus();
        await page.keyboard.press("Enter");
        await page.keyboard.press("ArrowRight");
        await page.keyboard.press("Enter");
        await page.getByRole("alert").first().waitFor({ timeout: 60_000 });
        await page.reload();
        await page
          .getByRole("status")
          .filter({ hasText: "has not answered since" })
          .waitFor({ timeout: 30_000 });
        await settle(page);
        return window(page);
      });
    },
  },

  /* ----------------------------------------------- codes, and how chats look */
  {
    guide: "using-baraza",
    name: "my-code",
    async take(studio) {
      const page = await (await studio.as("neema")).newPage();
      await publicly(studio, page);
      await page.goto(room(studio, "general"));
      await settle(page);
      await page.locator("[data-user-menu]").click();
      await page.getByRole("menuitem", { name: "My code" }).click();
      await settle(page);
      return region(page, page.getByRole("dialog"));
    },
  },
  {
    guide: "using-baraza",
    name: "channel-code",
    async take(studio) {
      const page = await (await studio.as("neema")).newPage();
      await publicly(studio, page);
      await page.goto(room(studio, "organisers"));
      await settle(page);
      await page
        .getByRole("button", { name: /^Options for/ })
        .last()
        .click();
      await page.getByRole("menuitem", { name: "Invite with a code" }).click();
      await page.getByRole("button", { name: "Make a code" }).click();
      await page.locator("[data-code] svg").waitFor();
      await settle(page);
      return region(page, page.getByRole("dialog"));
    },
  },
  {
    guide: "using-baraza",
    name: "scan",
    async take(studio) {
      const page = await (await studio.as("neema", media)).newPage();
      await lookingAtANotice(page);
      await page.goto(room(studio, "general"));
      await settle(page);
      await page.locator("[data-scan]").click();
      await page.getByText("Point the camera at the code.").waitFor();
      await settle(page);
      return region(page, page.getByRole("dialog"));
    },
  },
  {
    guide: "using-baraza",
    name: "chats",
    async take(studio) {
      const chats = "/api/me/preferences/chats";
      const usual = await as(studio, "amani", "GET", chats);
      const look = { mine: "#115e59", others: "", background: "pattern", pattern: "weave" };
      await as(studio, "amani", "PUT", chats, { ...usual, ...look });
      try {
        const page = await open(studio, "amani", "/settings?tab=appearance");
        const chooser = page.locator("section", { has: page.locator("[data-chat-sample]") }).last();
        return await region(page, chooser);
      } finally {
        await as(studio, "amani", "PUT", chats, usual);
      }
    },
  },

  /* ------------------------------------------------- the lists of files */
  {
    guide: "using-baraza",
    name: "files-panel",
    async take(studio) {
      await sharedByOrganisers(studio);
      const page = await open(studio, "neema", room(studio, "organisers"));
      await page.getByRole("button", { name: "Media and files", exact: true }).click();
      await page.getByRole("complementary", { name: "Media and files" }).waitFor();
      await settle(page);
      // Pictures that arrive late leave the newest message half out of sight.
      await page
        .locator("[aria-busy]")
        .filter({ has: page.locator("time") })
        .evaluate((log) => (log.scrollTop = log.scrollHeight));
      return window(page);
    },
  },
  {
    guide: "using-baraza",
    name: "your-files",
    async take(studio) {
      await sharedByOrganisers(studio);
      return window(await open(studio, "neema", "/settings?tab=files"));
    },
  },
  {
    guide: "hosting",
    name: "storage",
    async take(studio) {
      await sharedByOrganisers(studio);
      return window(await open(studio, "neema", "/storage"));
    },
  },
  // Last: what it leaves half sent counts in the space used.
  {
    guide: "using-baraza",
    name: "upload",
    async take(studio) {
      const page = await open(studio, "zawadi", room(studio, "nuxt"));
      // A slow connection, so the picture catches the upload part way.
      const cdp = await page.context().newCDPSession(page);
      await cdp.send("Network.emulateNetworkConditions", {
        offline: false,
        latency: 40,
        downloadThroughput: 4_000_000,
        uploadThroughput: 300_000,
      });
      await page.getByLabel("Choose files to attach").setInputFiles({
        name: "meetup-recording-raw.mp4",
        mimeType: "video/mp4",
        buffer: Buffer.alloc(24 * 1024 * 1024, 7),
      });
      await page.waitForTimeout(5000);
      return window(page);
    },
  },
];
