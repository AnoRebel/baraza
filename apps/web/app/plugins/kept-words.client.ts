/**
 * Lets the service worker answer for the words of the interface.
 *
 * nuxt-i18n-micro asks for them so that the request outlives the page
 * (keepalive), and Firefox sends such a request past the service worker, to a
 * network that may not be there. The words the worker keeps would never be
 * used, and the application would open offline without any.
 */
export default defineNuxtPlugin({
  name: "baraza:kept-words",
  // Before the words are first asked for.
  enforce: "pre",
  setup() {
    globalThis.$fetch = $fetch.create({
      onRequest({ request, options }) {
        if (String(request).includes("_locales/")) options.keepalive = false;
      },
    }) as typeof $fetch;
  },
});
