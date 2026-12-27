import { Events } from "@wailsio/runtime";

import * as Updater from "#bindings/updater";
import type { Settings, State } from "#bindings/updater/models";

/**
 * Whether there is a newer version, and what to do about it.
 *
 * Nothing here installs anything on its own. Checking says what exists,
 * downloading prepares it, and installing happens when somebody says so —
 * three steps rather than one, because replacing the application somebody is
 * using is their decision to make.
 */

/*
 * The shapes come from the generated bindings rather than being written again
 * here: they mirror the Go types, so a field that changes there stops this
 * compiling instead of quietly going missing at runtime.
 */
export type UpdateState = State;
export type UpdateSettings = Settings;

/** The page a version is downloaded from by hand, which also says more about it. */
const releasePage = (version: string) =>
  `https://github.com/AnoRebel/baraza/releases/tag/v${version}`;

export function useUpdates() {
  const state = useState<UpdateState | null>("update-state", () => null);
  const settings = useState<UpdateSettings | null>("update-settings", () => null);
  const busy = useState("update-busy", () => false);

  /*
   * What is going on, from Wails' updater's own events: how much has arrived,
   * then checking the signature. Null when nothing is under way.
   */
  const step = useState<"downloading" | "verifying" | "installing" | null>(
    "update-step",
    () => null,
  );
  const progress = useState<{ written: number; total: number; rate: number } | null>(
    "update-progress",
    () => null,
  );
  /** Whether what is going on was asked for here, and so ends here. */
  const asked = useState("update-asked", () => false);

  const payload = (event: { data?: unknown }) =>
    (Array.isArray(event.data) ? event.data[0] : event.data) as
      { written?: number; total?: number; rate?: number } | undefined;
  /** A download that began by itself is over, and may have left something ready. */
  const ended = () => {
    if (asked.value) return;
    step.value = progress.value = null;
    void refresh();
  };
  const offs = [
    Events.On("wails:updater:download-started", () => {
      step.value = "downloading";
      progress.value = null;
    }),
    Events.On("wails:updater:download-progress", (event: { data?: unknown }) => {
      const data = payload(event);
      step.value = "downloading";
      progress.value = {
        written: data?.written ?? 0,
        total: data?.total ?? 0,
        rate: data?.rate ?? 0,
      };
    }),
    Events.On("wails:updater:verifying", () => (step.value = "verifying")),
    Events.On("wails:updater:update-ready", ended),
    Events.On("wails:updater:error", ended),
  ];
  onScopeDispose(() => offs.forEach((off) => off()));

  async function refresh() {
    const [current, chosen] = await Promise.all([
      Updater.Service.UpdateState(),
      Updater.Service.UpdateSettings(),
    ]);

    state.value = current;
    settings.value = chosen;
  }

  /** Asks the feed now, whatever the schedule says. */
  async function check() {
    busy.value = true;
    try {
      state.value = await Updater.Service.CheckForUpdate();
    } finally {
      busy.value = false;
    }
  }

  /**
   * Runs a step for the version on screen, and gives what went wrong, if
   * anything did.
   *
   * Go downloads and installs whichever version it found last, without being
   * told one. Another may have been found since this one was drawn, so it is
   * asked first, and where there is, the new one is shown instead.
   */
  async function run(
    what: "downloading" | "installing",
    go: () => Promise<string | undefined>,
  ): Promise<string | undefined> {
    if (asked.value) return;
    const seen = state.value?.available;
    asked.value = busy.value = true;
    step.value = what;
    try {
      await refresh();
      if (state.value?.available === seen) return await go();
    } catch (error) {
      await refresh().catch(() => {});
      return error instanceof Error ? error.message : String(error);
    } finally {
      asked.value = busy.value = false;
      step.value = progress.value = null;
    }
  }

  /**
   * Fetches and verifies, leaving it ready rather than installing it. Neither
   * ready nor failed where a newer version was found meanwhile.
   */
  const download = () =>
    run("downloading", async () => {
      state.value = await Updater.Service.DownloadUpdate();
      return state.value.ready ? undefined : state.value.problem;
    });

  /**
   * Installs what was downloaded and restarts into it. Only a failure comes
   * back: otherwise the application is quitting, and there is nothing more to
   * press.
   */
  const install = () =>
    run("installing", async () => {
      if (!state.value?.ready) return;
      await Updater.Service.InstallUpdate();
      return new Promise(() => {});
    });

  /** Declines it, and removes what was downloaded. */
  async function discard() {
    await Updater.Service.DiscardUpdate();
    await refresh();
  }

  /** Asks about a version again tomorrow, or at the next start. */
  async function later(version: string) {
    await Updater.Service.LaterUpdate(version);
    await refresh();
  }

  /** Says nothing more until there is a newer one than this. */
  async function skip(version: string) {
    await Updater.Service.SkipUpdate(version);
    await refresh();
  }

  async function save(next: UpdateSettings) {
    await Updater.Service.SetUpdateSettings(next);
    await refresh();
  }

  return {
    state,
    settings,
    busy,
    step,
    progress,
    refresh,
    check,
    download,
    install,
    discard,
    later,
    skip,
    save,
    releasePage,
  };
}
