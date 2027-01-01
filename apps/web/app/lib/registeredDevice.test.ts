// @vitest-environment jsdom
import { ApiError } from "@baraza/types";
import { beforeEach, describe, expect, it, vi } from "vitest";

import { forgetDevice, registerDevice, renewDevice } from "./registeredDevice";

const browser = {
  toJSON: () => ({ endpoint: "https://push.example.test/a", keys: { p256dh: "x", auth: "y" } }),
} as unknown as PushSubscription;

function server(answer: () => Promise<unknown>) {
  return { post: vi.fn(answer) as never } as Parameters<typeof renewDevice>[0] & {
    post: ReturnType<typeof vi.fn>;
  };
}
const answering = (session: string) => server(async () => ({ session }));
const refusing = (reason?: string) =>
  server(async () =>
    Promise.reject(new ApiError({ code: "not-found", message: "no", reason }, 404)),
  );
const asked = (api: ReturnType<typeof server>) => api.post.mock.lastCall?.[1];

describe("registering a browser again by itself", () => {
  beforeEach(() => localStorage.clear());

  it("names the session it was last made with, to the same person", async () => {
    await registerDevice(answering("one"), "asha", browser);
    const api = answering("two");
    await renewDevice(api, "asha", browser);
    expect(asked(api)).toMatchObject({ renew: true, madeWith: "one" });
    await renewDevice(api, "asha", browser);
    expect(asked(api)).toMatchObject({ renew: true, madeWith: "two" });
  });

  it("says nothing of another person's, and leaves it to them", async () => {
    await registerDevice(answering("one"), "asha", browser);
    const juma = refusing("not_registered");
    await renewDevice(juma, "juma", browser);
    expect(asked(juma).madeWith).toBeUndefined();
    const asha = answering("two");
    await renewDevice(asha, "asha", browser);
    expect(asked(asha).madeWith).toBe("one");
  });

  it("forgets what was removed, and nothing for any other failure", async () => {
    await registerDevice(answering("one"), "asha", browser);
    await renewDevice(refusing(), "asha", browser);
    const removed = refusing("not_registered");
    await renewDevice(removed, "asha", browser);
    expect(asked(removed).madeWith).toBe("one");
    const api = refusing("not_registered");
    await renewDevice(api, "asha", browser);
    expect(asked(api).madeWith).toBeUndefined();
  });

  it("knows of none once it is turned off here", async () => {
    await registerDevice(answering("one"), "asha", browser);
    forgetDevice();
    const api = answering("two");
    await renewDevice(api, "asha", browser);
    expect(asked(api).madeWith).toBeUndefined();
  });
});
