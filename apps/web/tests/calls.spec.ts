import { expect, test, type Page } from "@playwright/test";

import { SESSION } from "../playwright.config";

import { canFail, failNow } from "./crash.helpers";
import { pageOf } from "./people";

/*
 * A two-person call, in a real browser with fake camera and microphone.
 *
 * The server's tests prove the signalling; the client's prove the state. What
 * neither shows is the media actually arriving: two browsers negotiating,
 * connecting, and each playing the other. So every wait here is on what the
 * page shows — a remote video with data in it, a mute mark on a tile, a line
 * in the timeline — never on time passing.
 *
 * Run by the calls-* projects, which launch each engine with fake media
 * devices and permission prompts answered.
 */

const run = Date.now().toString(36);
const callee = "neighbour";

// eslint-disable-next-line no-empty-pattern -- Playwright passes fixtures first
test.beforeEach(({}, testInfo) => {
  testInfo.skip(
    !testInfo.project.name.startsWith("calls"),
    "run by the calls projects, which give the browser fake media devices",
  );
});

/*
 * An API call from inside a signed-in page, on that page's session.
 *
 * Rather than a sign-in of its own: the sign-ins an address is allowed in
 * a quarter hour are shared with every other spec in the run, and the stored session is
 * already signed in.
 */
async function inPage(page: Page, method: string, path: string, body?: unknown) {
  return page.evaluate(
    async ({ method, path, body }) => {
      const response = await fetch(path, {
        method,
        credentials: "include",
        headers: body === undefined ? {} : { "Content-Type": "application/json" },
        body: body === undefined ? undefined : JSON.stringify(body),
      });
      return { status: response.status, text: await response.text() };
    },
    { method, path, body },
  );
}

/*
 * Whether the other person's camera is arriving here: a remote video with a
 * decoded frame in it, which only a connection that carries media gives.
 *
 * Video rather than sound because a stream holding a camera that sends
 * nothing waits for its first frame before saying anything about its sound,
 * so a voice-only tile has no readiness to wait on.
 */
async function hearsTheOther(page: Page) {
  await expect
    .poll(
      () =>
        page.evaluate(() => {
          const video = document.querySelector<HTMLVideoElement>(
            "[data-call-window] video[data-remote-video]",
          );
          const stream = video?.srcObject as MediaStream | null | undefined;
          const live = stream?.getVideoTracks().some((track) => track.readyState === "live");
          // HAVE_CURRENT_DATA, and a frame with a size: something was decoded.
          return Boolean(live) && (video?.readyState ?? 0) >= 2 && (video?.videoWidth ?? 0) > 0;
        }),
      { timeout: 30_000, message: "the other person's media never played" },
    )
    .toBe(true);
}

function callWindow(page: Page) {
  return page.locator("[data-call-window]");
}

test("two people call, see each other, mute, and leave", async ({ browser, baseURL }) => {
  test.slow();
  // Chromium and Firefox answer from their launch flags; WebKit only from
  // granted permissions.
  const permissions = test.info().project.name === "calls-webkit" ? ["camera", "microphone"] : [];
  const founderContext = await browser.newContext({
    baseURL,
    storageState: SESSION,
    permissions,
    // Its answers would not pass through what makes a part of the page fail.
    serviceWorkers: "block",
  });
  const founder = await founderContext.newPage();
  await canFail(founder);
  await founder.goto("/");
  // Arrived for good, or WebKit has this page's own navigation stop the next.
  await founder.locator("aside[data-chrome]").waitFor();
  const toggled = await inPage(founder, "PUT", "/api/admin/features/calls", { enabled: true });
  expect(toggled.status, "turning calls on").toBe(204);
  // A channel of its own, so the call lines it leaves are nobody else's.
  const created = await inPage(founder, "POST", "/api/rooms", {
    slug: `call-${run}`,
    name: `call-${run}`,
  });
  expect(created.status, `making the channel: ${created.text}`).toBeLessThan(300);
  const roomId = (JSON.parse(created.text) as { id: string }).id;
  // Opened afresh, so the application reads that the server now offers calls.
  await founder.goto(`/rooms/${roomId}`);

  // An engine without WebRTC hides calls, and the honest answer is a skip
  // naming why rather than a failure about a missing button.
  const webrtc = await founder.evaluate(
    () => typeof RTCPeerConnection === "function" && Boolean(navigator.mediaDevices?.getUserMedia),
  );
  test.skip(!webrtc, "this engine build has no WebRTC");

  // Start.
  await founder.getByRole("button", { name: "Start a call" }).click();
  await expect(
    callWindow(founder).getByRole("button", { name: "Leave", exact: true }),
  ).toBeVisible();
  await callWindow(founder).getByRole("button", { name: "Turn camera on" }).click();

  // The other joins from the bar the conversation shows, with their camera.
  const other = await pageOf(browser, baseURL!, callee, { permissions });
  await other.goto("/");
  const joined = await inPage(other, "POST", `/api/rooms/${roomId}/join`);
  expect(joined.status, "the callee joining the channel").toBeLessThan(300);
  await other.goto(`/rooms/${roomId}`);
  const banner = other.locator("[data-call-banner]");
  await banner.getByRole("button", { name: "Join with video" }).click();
  await expect(callWindow(other).getByRole("button", { name: "Leave", exact: true })).toBeVisible();

  // Both see the other's camera arrive.
  await hearsTheOther(founder);
  await hearsTheOther(other);

  // Muting shows on the other side, on that person's tile.
  await callWindow(other).getByRole("button", { name: "Mute", exact: true }).click();
  const calleeTile = callWindow(founder).locator("li", { hasText: callee });
  await expect(calleeTile.locator('[aria-label="Muted"]')).toBeVisible();

  // A page that cannot be drawn does not touch the call.
  await failNow(founder, "settings");
  await founder.locator('aside[data-chrome] a[href="/settings"]').first().click();
  const failed = founder.locator("[data-crash]");
  await expect(failed).toBeVisible();
  await hearsTheOther(founder);

  // Nor does its own window failing end it: what the other says still plays,
  // it can be left from there, and the window can be had again.
  // This build of WebKit now and then never starts a second element on the same
  // stream, so there it is only asked whether the sound is still arriving.
  const starts = test.info().project.name !== "calls-webkit";
  await failNow(founder, "CallTiles");
  await founder.locator('aside[data-chrome] a[href="/projects"]').first().click();
  await expect(failed).toHaveCount(0);
  await callWindow(founder).getByRole("button", { name: "Expand" }).click();
  await expect(failed.getByRole("button", { name: "Leave", exact: true })).toBeVisible();
  await expect
    .poll(() =>
      failed.locator("video").evaluate((video: HTMLVideoElement, starts) => {
        const heard = (video.srcObject as MediaStream | null)?.getAudioTracks() ?? [];
        return !(starts && video.paused) && heard.some((track) => track.readyState === "live");
      }, starts),
    )
    .toBe(true);
  await expect(callWindow(other).locator("li")).toHaveCount(2);
  await failNow(founder);
  await failed.getByRole("button", { name: "Try again" }).click();
  await expect(callWindow(founder).locator("li")).toHaveCount(2);
  if (starts) await hearsTheOther(founder);
  await founder.goBack();
  await founder.goBack();

  // Leaving: the last one out ends the call, and its end is a line in the
  // conversation.
  await callWindow(other).getByRole("button", { name: "Leave", exact: true }).click();
  await expect(callWindow(other)).toHaveCount(0);
  await callWindow(founder).getByRole("button", { name: "Leave", exact: true }).click();
  await expect(callWindow(founder)).toHaveCount(0);
  await expect(founder.getByRole("note").filter({ hasText: "The call ended after" })).toBeVisible();
  await expect(founder.getByRole("note").filter({ hasText: "started a call" })).toBeVisible();

  await other.context().close();
  await founderContext.close();
});
