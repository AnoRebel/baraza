import { beforeEach, describe, expect, it, vi } from "vitest";

import { ApiError } from "@baraza/types";

const sent: { path: string; body: unknown }[] = [];
vi.stubGlobal("useApi", () => ({
  post: async (path: string, body: unknown) => {
    sent.push({ path, body });
    return { kind: "server", from: "Amina", member: true };
  },
}));

const { invitationRefusal, invitationSecret, useInvitations } = await import("./useInvitations");

const token = "wUvZ0a1b2c3d4e5f6g7h8i9j0k1l2m3n4o5p6q7r-_A";
const here = ["https://baraza.example", "localhost:8099", undefined, ""];

describe("reading an invitation somebody pasted or typed", () => {
  it.each([
    ["a whole link", `https://baraza.example/invite/${token}`, token],
    ["a link with spaces around it", `  https://BARAZA.example/invite/${token}/ `, token],
    ["a link with no scheme", `localhost:8099/invite/${token}`, token],
    ["a link a messenger added to", `https://baraza.example/invite/${token}?utm=x#y`, token],
    ["only the path", `/invite/${token}`, token],
    ["the secret alone", token, token],
    ["a short code as it was read out", "abcd-efgh 23", "abcdefgh23"],
  ])("takes %s", (_, given, secret) => {
    expect(invitationSecret(given, here)).toBe(secret);
  });

  it.each([
    ["nothing", "   "],
    ["another baraza's link", `https://other.example/invite/${token}`],
    ["a look-alike host", `https://baraza.example.evil.example/invite/${token}`],
    ["a host behind a name", `https://baraza.example@evil.example/invite/${token}`],
    ["another page here", "https://baraza.example/rooms/1"],
    ["a script", `javascript:alert(1)//invite/${token}`],
  ])("refuses %s", (_, given) => {
    expect(invitationSecret(given, here)).toBeNull();
  });
});

describe("asking about an invitation", () => {
  beforeEach(() => void sent.splice(0));

  it("sends a link's secret and a short code each as what it is", async () => {
    const { look, redeem } = useInvitations();
    await look(token);
    await redeem("ABCDEFGH23");
    expect(sent).toEqual([
      { path: "/api/invitations/look", body: { token } },
      { path: "/api/invitations/redeem", body: { code: "ABCDEFGH23" } },
    ]);
  });
});

describe("refused an account", () => {
  it.each([
    ["invitation_required", "invitation.needed"],
    ["invitation_unusable", "invitation.unusable"],
    [undefined, undefined],
  ])("says what a refusal marked %s means", (reason, words) => {
    // The message is never read: another refusal may speak of invitations too.
    const refusal = new ApiError({ code: "forbidden", reason, message: "an invitation" }, 403);
    expect(invitationRefusal(refusal)).toBe(words);
  });
});
