import { describe, expect, it } from "vitest";

import { whyNoCalls } from "./useCallSupport";

const fine = { desktop: false, answer: null, webrtc: true, media: true, secure: true };

describe("why calls are not offered", () => {
  it("says linux in the Linux app even where RTCPeerConnection exists", () => {
    expect(whyNoCalls({ ...fine, desktop: true, answer: "linux" })).toBe("linux");
  });
  it("offers nothing, and says nothing, until the desktop has answered", () => {
    expect(whyNoCalls({ ...fine, desktop: true, answer: null })).toBe("asking");
  });
  it("leaves other desktops and every browser as they were", () => {
    expect(whyNoCalls({ ...fine, desktop: true, answer: "" })).toBeNull();
    expect(whyNoCalls(fine)).toBeNull();
    expect(whyNoCalls({ ...fine, webrtc: false })).toBe("no-webrtc");
    expect(whyNoCalls({ ...fine, media: false })).toBe("no-media");
    expect(whyNoCalls({ ...fine, media: false, secure: false })).toBe("insecure");
  });
});
