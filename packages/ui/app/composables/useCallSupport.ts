/**
 * What the application knows about this machine that a page cannot see for
 * itself, when calls cannot work on it — "linux" in the Linux desktop app, where
 * calls do not work yet. Resolves the reason, or an empty string when nothing is known
 * missing. Provided by the desktop application; a browser needs none.
 */
export type CallSupportCheck = () => Promise<string>;

export const callSupportKey = Symbol("baraza.callSupport") as InjectionKey<CallSupportCheck>;

/** Why this device cannot take part in a call, as a reason the interface words. */
export type CallUnsupported = "asking" | "insecure" | "no-webrtc" | "no-media" | "linux";

/**
 * Why calls cannot be offered here, or null. The desktop's answer comes first,
 * before anything the page can see; until it has arrived nothing is offered,
 * and nothing is said ("asking"). Without a desktop there is nothing to ask.
 */
export function whyNoCalls(here: {
  desktop: boolean;
  answer: string | null;
  webrtc: boolean;
  media: boolean;
  secure: boolean;
}): CallUnsupported | null {
  if (here.desktop) {
    if (here.answer === null) return "asking";
    if (here.answer === "linux") return "linux";
  }
  if (!here.webrtc) return "no-webrtc";
  if (!here.media) return here.secure ? "no-media" : "insecure";
  return null;
}
