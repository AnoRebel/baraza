/**
 * Applies the interface preferences from the moment the application starts.
 *
 * A plugin rather than a call in each client's root, so neither client can
 * forget it: the head script has already set motion and density before the
 * first paint, and this is what keeps them current afterwards — when somebody
 * changes their choice, or their operating system's.
 *
 * The language is decided here, before the module that holds the words asks for
 * any. Left to itself the module goes by a cookie, which it writes whether or
 * not anybody chose.
 */
export default defineNuxtPlugin({
  name: "baraza:interface",
  enforce: "pre",
  setup(nuxt) {
    const { language } = useInterfacePreferences();
    useI18nLocale().setLocale(language.value);

    const speak = () => void nuxt.$switchLocale(language.value);
    watch(language, () => {
      // It goes to the page that is open once more. Before the first one is,
      // that would be in place of the page somebody asked for.
      if (nuxt.isHydrating) nuxt.hooks.hookOnce("app:suspense:resolve", speak);
      else speak();
    });
  },
});
