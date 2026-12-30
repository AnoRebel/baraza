import type { DriveStep } from "driver.js";

import { onScreen } from "#layers/ui/app/lib/tours";

/**
 * The introduction somebody gets the first time they arrive.
 *
 * Four things, which is about as much as anybody takes in at once: where the
 * conversations are, how to find something, how to start a channel, and where
 * they will be told about a message. Everything else is discoverable by
 * looking, and a tour that explains what is already obvious is the kind people
 * skip — which then costs the useful parts too.
 *
 * Targets are data-tour attributes rather than classes or structure. A tour
 * that breaks when somebody restyles a button is a tour that quietly stops
 * working, and nobody notices until a new colleague asks what happened to it.
 */
export function chatTour(say: (key: string) => string): DriveStep[] {
  return [
    {
      element: "[data-tour='channels']",
      popover: {
        title: say("tour.conversations.title"),
        description: say("tour.conversations.body"),
        side: "right",
        align: "start",
      },
    },
    {
      element: "[data-tour='search']",
      popover: {
        title: say("tour.finding.title"),
        description: say("tour.finding.body"),
        side: "right",
        align: "start",
      },
    },
    {
      element: "[data-tour='create']",
      popover: {
        title: say("tour.starting.title"),
        description: say("tour.starting.body"),
        side: "right",
        align: "end",
      },
    },
    {
      element: "[data-tour='notifications']",
      popover: {
        title: say("tour.missed.title"),
        description: say("tour.missed.body"),
        side: "top",
        align: "end",
      },
    },
  ];
}

/**
 * The introduction to files, for somebody who has had the first.
 *
 * Its own rather than more steps on the first, which whoever has seen that one
 * would never be shown.
 *
 * On a phone the files are in the conversation's menu, so that button is where
 * the first two both point. The last is in the sidebar, and is passed over
 * where that is put away.
 */
export function filesTour(say: (key: string) => string): DriveStep[] {
  return [
    {
      element: "[data-tour~='files']",
      popover: {
        title: say("files.title"),
        description: say("tour.files.body"),
        side: "bottom",
        align: "end",
      },
    },
    {
      element: "[data-tour~='options']",
      popover: {
        title: say("tour.downloads.title"),
        description: say("tour.downloads.body"),
        side: "bottom",
        align: "end",
      },
    },
    {
      element: "[data-tour='settings']",
      popover: {
        title: say("files.mine.title"),
        description: say("tour.yours.body"),
        side: "top",
        align: "start",
      },
    },
  ];
}

/**
 * The introduction to codes and to how chats look, for somebody who has had the
 * other two: what they would not come across, and what was not there when they
 * had them.
 *
 * All in the sidebar. The one to somebody's own code is passed over on a baraza
 * whose address is not known, where there is none.
 */
export function codesTour(say: (key: string) => string): DriveStep[] {
  return [
    {
      element: "[data-scan]",
      popover: {
        title: say("scan.title"),
        description: say("tour.scan.body"),
        side: "right",
        align: "start",
      },
    },
    {
      element: "[data-tour='code']",
      popover: {
        title: say("code.myCode"),
        description: say("tour.code.body"),
        side: "top",
        align: "start",
      },
    },
    {
      element: "[data-tour='settings']",
      popover: {
        title: say("tour.look.title"),
        description: say("tour.look.body"),
        side: "top",
        align: "start",
      },
    },
  ];
}

/**
 * Whether somebody is in the middle of something an introduction would
 * interrupt: a message being written, a call, or anything open over or beside
 * the conversation.
 */
export function busy(): boolean {
  const open =
    "[role=dialog], [role=alertdialog], [role=menu], [data-panel], [data-call-window], [data-uploads]";
  if (document.querySelector(open)) return true;

  return [...document.querySelectorAll<HTMLTextAreaElement>("main textarea")].some((box) =>
    box.value.trim(),
  );
}

/**
 * Waits for what an introduction points at, for as long as it is wanted.
 *
 * The sidebar mounts after the layout, and a conversation has to load. Only
 * once it is on the screen: on a phone the sidebar slides in, and the
 * introduction would be drawn beside where it was on the way.
 */
export async function appears(selector: string, wanted: () => boolean): Promise<boolean> {
  const deadline = Date.now() + 10_000;

  while (wanted() && Date.now() < deadline) {
    if (onScreen(selector)) return true;
    await new Promise((resume) => setTimeout(resume, 50));
  }
  return false;
}
