import type { Page } from "@playwright/test";

/*
 * Making a part of the built application fail, without anything in it for that.
 *
 * The files a page fetches are changed on their way: each component first asks
 * the page whether it is to fail, by the name the build keeps for it. A check
 * says which, and may say otherwise later.
 */

type Failing = Window & { failing?: Set<string>; failIfAsked?: (name: string) => void };

const SETUP =
  /(__name:`(\w+)`(?:(?!__name:)[^])*?[,{](?:async )?setup\((?:[^()]|\([^()]*\))*\)\{)/g;

/** The changed files, which are the same for every check. */
const changed = new Map<string, string>();

/** To be called before the page is opened. The service worker has to be blocked. */
export async function canFail(page: Page, ...from: string[]) {
  await page.addInitScript((names) => {
    const here = window as Failing;
    here.failing = new Set(names);
    here.failIfAsked = (name) => {
      if (here.failing!.has(name)) throw new Error(`${name} was asked to fail`);
    };
  }, from);
  await page.route("**/_nuxt/*.js", async (route) => {
    const url = route.request().url();
    try {
      if (!changed.has(url)) {
        const body = await (await route.fetch()).text();
        changed.set(url, body.replace(SETUP, "$1window.failIfAsked?.(`$2`);"));
      }
      await route.fulfill({ contentType: "text/javascript", body: changed.get(url) });
    } catch {
      // The check is over, and the page with it, before all of it had come.
    }
  });
}

/** Which components fail from now on, when they are next set up. */
export async function failNow(page: Page, ...names: string[]) {
  await page.evaluate((names) => void ((window as Failing).failing = new Set(names)), names);
}

/** Has the file of one component not arrive, for as long as the answer says so. */
export async function notFetched(page: Page, component: string, still = () => true) {
  await page.route("**/_nuxt/*.js", async (route) => {
    try {
      const response = await route.fetch();
      const missing = still() && (await response.text()).includes(`__name:\`${component}\``);
      await (missing ? route.abort() : route.fulfill({ response }));
    } catch {
      // As above.
    }
  });
}
