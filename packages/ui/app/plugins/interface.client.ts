import type { Language } from "#layers/ui/app/lib/interface";
import { spoken } from "#layers/ui/app/lib/spoken";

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
    const { language, languageAsked } = useInterfacePreferences();
    const words = useI18nLocale();
    words.setLocale(language.value);
    watchEffect(() => (spoken.value = words.locale.value as Language));

    // Changing it goes to the page that is open once more, in place of any that
    // somebody is on their way to. So it waits for the first one and for the
    // next, which also makes good what a page opened meanwhile put a stop to.
    let open = !nuxt.isHydrating;
    function follow(wait = true) {
      if (!open || (wait && nuxt._middlewareTo) || nuxt.$getLocale() === language.value) return;
      // Again once done, in case another was asked for while its words came.
      void nuxt.$switchLocale(language.value).then((done) => done && follow());
    }
    // Asked for a second time, it is not to wait.
    watch([language, languageAsked], ([now], [before]) => follow(now !== before));
    const router = useRouter();
    router.afterEach(() => follow());
    // Going anywhere takes away the page that says what went wrong.
    const error = useError();
    router.onError(() => {
      if (!error.value) follow();
    });
    nuxt.hooks.hookOnce("app:suspense:resolve", () => {
      open = true;
      follow();
    });
  },
});
