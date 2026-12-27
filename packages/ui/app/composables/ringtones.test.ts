// @vitest-environment jsdom
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { nextTick, ref } from "vue";

/*
 * How calls ring, on this device.
 *
 * The settings belong to a server, so the desktop client's servers do not
 * share them; a person's own tone wins over the default; a tone that has gone
 * falls back rather than ringing silence; and vibration is separate from the
 * sound, so a muted ringer still buzzes.
 */

const server = ref({ canonicalAddress: "one.example", name: "One" });

async function ringtones() {
  vi.resetModules();
  vi.stubGlobal("useServerInfo", () => ({ info: server }));
  vi.stubGlobal("useI18n", () => ({ $ts: (key: string) => key }));
  const module = await import("./useRingtones");
  return module.useRingtones();
}

beforeEach(() => {
  localStorage.clear();
  server.value = { canonicalAddress: "one.example", name: "One" };
});
afterEach(() => vi.unstubAllGlobals());

describe("ringtones", () => {
  it("keeps each server's settings apart", async () => {
    const r = await ringtones();
    r.setDefault("soft");
    expect(r.toneFor("amina@one.example")).toBe("soft");

    server.value = { canonicalAddress: "two.example", name: "Two" };
    expect(r.toneFor("amina@one.example")).toBe("knock");
  });

  it("knocks until somebody chooses, and never keeps the default as a choice", async () => {
    const r = await ringtones();
    expect(r.tones.value[0]!.id).toBe("knock");
    r.setMuted(true);
    r.setPersonTone("baraka@one.example", "low");
    r.setPersonTone("baraka@one.example", null);
    await nextTick();
    expect(r.toneFor("amina@one.example")).toBe("knock");
    expect(localStorage.getItem("baraza.ringtones")).not.toContain('"tone"');

    // Nor when a tone somebody added goes: another's is no choice of theirs.
    const added = async () => {
      await r.addTone(new File(["x"], "mine.mp3", { type: "audio/mpeg" }));
      return r.settings.value.custom.at(-1)!.id;
    };
    r.removeTone(await added());
    await nextTick();
    expect(localStorage.getItem("baraza.ringtones")).not.toContain('"tone"');

    // A tone they chose stays chosen, until it is that one that goes.
    const mine = await added();
    r.setDefault("low");
    r.removeTone(mine);
    expect(r.settings.value.tone).toBe("low");
    const chosen = await added();
    r.setDefault(chosen);
    r.removeTone(chosen);
    await nextTick();
    expect(r.settings.value.tone).toBe("knock");
    expect(localStorage.getItem("baraza.ringtones")).not.toContain('"tone"');
  });

  it("rings somebody's own tone, and falls back when it is gone", async () => {
    const r = await ringtones();
    r.setDefault("low");
    r.setPersonTone("baraka@one.example", "bright");
    expect(r.toneFor("baraka@one.example")).toBe("bright");
    expect(r.toneFor("amina@one.example")).toBe("low");

    r.setPersonTone("baraka@one.example", "custom-missing");
    expect(r.toneFor("baraka@one.example")).toBe("knock");
  });

  it("refuses a file that is not audio, or too large to keep", async () => {
    const r = await ringtones();
    expect(await r.addTone(new File(["x"], "notes.txt", { type: "text/plain" }))).toBe("not-audio");
    const big = new File([new Uint8Array(500 * 1024)], "song.mp3", { type: "audio/mpeg" });
    expect(await r.addTone(big)).toBe("too-large");
    expect(r.settings.value.custom).toHaveLength(0);
  });

  it("vibrates with the ringer muted, and stops when the ring does", async () => {
    const vibrate = vi.fn(() => true);
    Object.defineProperty(navigator, "vibrate", { value: vibrate, configurable: true });
    const r = await ringtones();
    r.setMuted(true);

    const stop = r.ring("amina@one.example");
    expect(vibrate).toHaveBeenCalledWith([400, 200, 400]);
    stop();
    expect(vibrate).toHaveBeenLastCalledWith(0);

    r.setVibrate(false);
    vibrate.mockClear();
    r.ring("amina@one.example")();
    expect(vibrate).not.toHaveBeenCalled();
  });
});

/*
 * Making the sound. A page nobody has touched may not play any: its clock
 * stands at nothing until somebody does, so whatever was scheduled meanwhile
 * would all be heard at once.
 */
describe("sounding", () => {
  const started: number[] = [];
  let allow: () => void;
  let context: { state: string; currentTime: number };

  class Context {
    state = "suspended";
    currentTime = 0;
    sampleRate = 8000;
    destination = {};
    constructor() {
      context = this;
    }
    resume = () =>
      new Promise<void>((resolve) => {
        allow = () => {
          this.state = "running";
          resolve();
        };
      });
    close = () => {
      this.state = "closed";
      return Promise.resolve();
    };
    #node = () => {
      const level = { value: 0, setValueAtTime() {}, exponentialRampToValueAtTime() {} };
      return {
        frequency: level,
        gain: level,
        connect: (to: unknown) => to,
        start: (at: number) => started.push(at),
        stop() {},
      };
    };
    createOscillator = this.#node;
    createGain = this.#node;
    createBufferSource = this.#node;
    createBiquadFilter = this.#node;
    createBuffer = () => ({ getChannelData: () => new Float32Array(1) });
  }

  beforeEach(() => {
    started.length = 0;
    vi.useFakeTimers();
    vi.stubGlobal("AudioContext", Context);
  });
  afterEach(() => vi.useRealTimers());

  const oneSet = [0, 0.25];

  it("waits until the page may sound, then plays one set at a time", async () => {
    const r = await ringtones();
    const stop = r.play("classic");
    await vi.advanceTimersByTimeAsync(6000);
    expect(started).toEqual([]);

    allow();
    await vi.advanceTimersByTimeAsync(0);
    expect(started).toEqual(oneSet);

    context.currentTime = 2;
    await vi.advanceTimersByTimeAsync(2000);
    expect(started).toEqual([...oneSet, 2, 2.25]);

    // Suspended again, as a phone does for a call of its own.
    context.state = "suspended";
    await vi.advanceTimersByTimeAsync(4000);
    expect(started).toHaveLength(4);
    stop();
  });

  it("stays silent when stopped before the page may sound", async () => {
    const r = await ringtones();
    r.play("knock")();
    allow();
    await vi.advanceTimersByTimeAsync(6000);
    expect(started).toEqual([]);
  });
});
