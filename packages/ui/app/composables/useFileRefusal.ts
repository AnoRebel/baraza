import { isApiError } from "@baraza/types";

/** Why a file could not be deleted, in words for whoever asked. */
export function useFileRefusal() {
  const { $ts } = useI18n();

  /** The server's own word for it where it gave one, else what it answered. */
  const codeOf = (cause: unknown) => (isApiError(cause) ? (cause.reason ?? cause.code) : cause);

  /** From what went wrong, or from the server's word for it. */
  function whyNot(cause: unknown): string {
    switch (codeOf(cause)) {
      case "file_scheduled":
        return $ts("files.deleteScheduled");
      case "file_is_cover":
        return $ts("files.deleteCover");
      case "forbidden":
        return $ts("files.deleteRefused");
      default:
        return $ts("files.deleteFailed");
    }
  }

  /** Whether asking again would be answered the same until something else changes. */
  const isFinal = (cause: unknown) =>
    ["file_scheduled", "file_is_cover", "forbidden"].includes(String(codeOf(cause)));

  return { whyNot, isFinal };
}
