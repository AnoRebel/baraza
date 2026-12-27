import { callSupportKey } from "#layers/ui/app/composables/useCallSupport";
import * as Shell from "#bindings/shell";

/**
 * Whether calls work in the app on this machine, as only Go can tell: on Linux
 * they do not yet. The window says so rather than offering a call that would
 * fail.
 */
export default defineNuxtPlugin({
  name: "baraza:calls",
  setup(nuxtApp) {
    nuxtApp.vueApp.provide(callSupportKey, () => Shell.CallSupport.Missing());
  },
});
