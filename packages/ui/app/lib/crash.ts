import type { ComponentInternalInstance, ComponentPublicInstance } from "vue";

/*
 * Vue says where an error came from with words in development and with a link
 * ending in a number in production. Only setting up, drawing and updating leave
 * a part undrawn; a click, a watcher or a hook leaves it on the screen.
 */
const PART = /#runtime-(?:0|1|15)$|^(?:setup function|render function|component update)$/;
const FILE = /#runtime-13$|^async component loader$/;

/** Whether an error left a part undrawn, or the part's own file never came. */
export function crashOf(info: string): "part" | "file" | null {
  return PART.test(info) ? "part" : FILE.test(info) ? "file" : null;
}

/** The nearest component, from where an error was up, that is the one looked for. */
export function crashedIn(
  instance: ComponentPublicInstance | null,
  wanted: (at: ComponentInternalInstance) => boolean,
): ComponentInternalInstance | null {
  let at = instance?.$ ?? null;
  while (at && !wanted(at)) at = at.parent;
  return at;
}

/**
 * An error in its own words, for whoever is asked for help: its name and its
 * message, without what may be somebody's. An address loses what follows a
 * question mark, and the code of an invitation, a call or a sign-in. A quoted
 * piece is kept only where it names something in the program.
 */
export function crashDetails(error: unknown): string {
  const { name, message } = Object(error) as Partial<Error>;
  const told = String(message ?? "")
    .replace(/(?<=[\w/])[?#][^\s"')]*/g, "")
    .replace(/\/(invit\w*|call|calls|recover\w*|confirm\w*|oauth|tokens?)\/[^\s"'),]+/gi, "/$1/…")
    .replace(/( operator to search for .*? in | on (?:string|symbol|number) ).*/s, "$1…")
    .replace(/(["'`])(.*?)\1/gs, (all, _, words: string) =>
      name === "TypeError" && /^[\w$.[\]()#]{1,60}$/.test(words) ? all : "…",
    );
  const words = [...told].slice(0, 300).join("");
  return words ? `${name || "Error"}: ${words}` : name || "Error";
}

/** Whether the keyboard is nowhere, which is where it goes when its element does. */
export function focusLost(): boolean {
  return !document.activeElement || document.activeElement === document.body;
}
