import type { Attachment } from "@baraza/types";

/**
 * Which marked attachments are covered, and uncovering one.
 *
 * Per attachment and per place rather than remembered: revealing one image is
 * a decision about that image, and somebody who uncovered something yesterday
 * has not agreed to be shown everything today. It resets when what shows them
 * is opened again, which is the safe direction to be wrong in.
 */
export function useSensitiveMedia() {
  const { obscureSensitiveMedia } = useServerInfo();
  const { allow } = useMediaLoading();
  const { markOf } = useSensitiveMarks();
  const revealed = ref(new Set<string>());

  /** Whether this attachment should currently be covered. */
  function covered(attachment: Attachment): boolean {
    if (!markOf(attachment).sensitive || !obscureSensitiveMedia.value) return false;
    return !revealed.value.has(attachment.id);
  }

  function reveal(attachment: Attachment) {
    // A new Set rather than mutating: Vue does track Set mutations, but
    // replacing it keeps this obvious to read alongside the check above.
    revealed.value = new Set(revealed.value).add(attachment.id);
    // Nobody uncovers a photo to be asked whether to download it.
    allow(attachment.id);
  }

  return { covered, reveal };
}

/**
 * Where to fetch the preview of an attachment, uncovered or as a cover.
 *
 * The server serves a placeholder for anything marked sensitive unless asked
 * otherwise, so revealing means fetching again with a parameter — not removing
 * a blur from something already downloaded. That is the whole point: until
 * this is asked for, the detail has not left the server.
 *
 * Asked for only of what is known to be marked. A mark this page was not told
 * of is not known here, and the plain address is what lets the server cover the
 * photo all the same.
 *
 * A cover has an address of its own, which the server takes for the plain one,
 * so that a photo kept from before it was marked is not found in its place.
 */
export function usePreviewSource() {
  const mediaUrl = useMediaUrl();
  const { markOf } = useSensitiveMarks();

  return function previewSource(attachment: Attachment, covered = false): string {
    const url = mediaUrl(attachment.previewUrl);
    if (!url || !markOf(attachment).sensitive) return url;
    return `${url}${url.includes("?") ? "&" : "?"}${covered ? "cover" : "reveal"}=1`;
  };
}
