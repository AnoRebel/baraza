import type { InvitationView } from "@baraza/types";
import { isApiError } from "@baraza/types";

const withoutSpacing = (text: string) => text.replace(/[\s_-]/g, "");

/** A short code has ten characters, however it was spaced; a link's secret 43. */
const isCode = (secret: string) => withoutSpacing(secret).length === 10;

const hostOf = (address: string) =>
  address
    .replace(/^https?:\/\//i, "")
    .split("/")[0]!
    .toLowerCase();

/**
 * The secret in what somebody pasted or typed: a whole link, or a short code.
 *
 * Null for anything else, a link to another baraza included: its secret is that
 * baraza's, and must not be sent to this one.
 *
 * @param here - The addresses this baraza goes by, with or without a scheme.
 */
export function invitationSecret(given: string, here: (string | undefined)[]): string | null {
  const text = given.trim();
  const link = /^(?:https?:\/\/)?([^/?#]*)\/invite\/([^/?#]+)\/?(?:[?#].*)?$/i.exec(text);
  if (link) {
    const [, host, secret] = link;
    const ours = here.some((address) => address && hostOf(address) === host!.toLowerCase());
    return !host || ours ? secret! : null;
  }
  if (!text || /[/:?#]/.test(text)) return null;
  return isCode(text) ? withoutSpacing(text) : text;
}

/** What to say to somebody refused an account for want of a good invitation. */
export function invitationRefusal(cause: unknown) {
  switch (isApiError(cause) ? cause.reason : undefined) {
    case "invitation_required":
      return "invitation.needed";
    case "invitation_unusable":
      return "invitation.unusable";
    default:
      return undefined;
  }
}

/** Looking at an invitation and accepting it, and a channel's own invitations. */
export function useInvitations() {
  const api = useApi();
  const sent = (secret: string) => (isCode(secret) ? { code: secret } : { token: secret });

  return {
    /** What an invitation is for. Uses nothing up. */
    look: (secret: string) => api.post<InvitationView>("/api/invitations/look", sent(secret)),
    redeem: (secret: string) => api.post<InvitationView>("/api/invitations/redeem", sent(secret)),
    /** Makes one for a channel. Its link comes back now and never again. */
    issue: (roomId: string, terms: { expiresInHours?: number; maxUses?: number }) =>
      api.post<ServerInvitation>(`/api/rooms/${roomId}/invitations`, terms),
    list: (roomId: string) => api.get<ServerInvitation[]>(`/api/rooms/${roomId}/invitations`),
    revoke: (id: string) => api.delete(`/api/invitations/${id}`),
  };
}
