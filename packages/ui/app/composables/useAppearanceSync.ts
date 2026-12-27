import type { Appearance } from "@baraza/types";

/**
 * Keeps the interface's colours in step with the server.
 *
 * Two sources, resolved in one place: the operator's defaults, which everybody
 * gets, and this person's own choice, which overrides them. Both arrive
 * asynchronously and either may arrive first, so this reacts to whichever has
 * turned up rather than assuming an order.
 *
 * Called once, from the root component of each client. Anything that applied
 * these separately would race — which is what the web application did before,
 * clearing a person's accent whenever the operator had set none.
 */
export function useAppearanceSync() {
  const theme = useTheme();
  const { branding } = useServerInfo();
  const api = useApi();

  /** What the server has stored for this person, once it is known. */
  const mine = useState<Appearance | undefined>("appearance-mine", () => undefined);

  const { user } = useAuth();

  async function ask() {
    const who = user.value?.id;
    try {
      const held = await api.get<Appearance>("/api/me/preferences/appearance");
      // Somebody else may be here by now, and this is not about them.
      if (user.value?.id === who) theme.learn(held);
    } catch {
      /*
       * Signed out, or nothing reachable. The operator's defaults still apply,
       * and this browser's own stored choice was applied before the first
       * paint — so somebody sees what they chose either way.
       */
    }
  }

  onMounted(ask);

  // Signing in and out does not load the page again, so whoever comes next
  // would otherwise go on seeing the last person's colours.
  watch(
    () => user.value?.id,
    (who) => {
      theme.forget();
      if (who) void ask();
    },
  );

  watchEffect(() => {
    theme.settle({ accent: branding.value.accent, palette: branding.value.palette }, mine.value);
  });
}
