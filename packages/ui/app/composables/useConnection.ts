import { createGlobalState, useNetwork } from "@vueuse/core";
import { computed } from "vue";

/**
 * What the browser says of the connection, followed as it changes.
 *
 * Few of them say: Safari, Firefox, the desktop application's webview and
 * Chrome on a computer do not report the connection's type.
 */
export const useConnection = createGlobalState(() => {
  const { type, saveData } = useNetwork();

  /** On mobile data, or on a device asking to use less of it. */
  const metered = computed(() => Boolean(saveData.value) || type.value === "cellular");
  /** Whether this browser reports the connection's type. */
  const tells = computed(() => Boolean(type.value) && type.value !== "unknown");

  return { metered, tells };
});
