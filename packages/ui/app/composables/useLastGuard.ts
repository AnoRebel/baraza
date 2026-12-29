import { onErrorCaptured } from "vue";

import { crashOf } from "#layers/ui/app/lib/crash";

/**
 * For the root of each client: what no CrashGuard is round, such as the shell
 * itself or signing in, leaves nothing to stand beside when it cannot be drawn.
 * The error page takes over then, rather than a blank one.
 */
export function useLastGuard() {
  onErrorCaptured((error, _, info) => {
    if (!crashOf(info)) return;
    console.error(error);
    showError(error);
    return false;
  });
}
