import { useEventListener, useTimeoutFn } from "@vueuse/core";
import { nextTick, onScopeDispose, ref, type Ref } from "vue";

import { isTyping } from "#layers/ui/app/lib/shortcuts";

/** A call, a tour, or anything else that is open over the page. */
const OPEN = [
  '[role="dialog"]',
  '[role="alertdialog"]',
  '[role="menu"]',
  // Some lists of choices stay on the page while they are closed.
  '[role="listbox"]:not([style*="display: none"])',
  "[data-call-window]",
  // Answered, or asked to be let in, with no call yet to see.
  "[data-call-joining]",
  ".driver-popover",
].join();

const TEXT_BOX =
  "textarea, input:not([type=checkbox], [type=radio], [type=range], [type=color], [type=file], [type=button], [type=submit])";

/**
 * Runs something now, and again after each change to what is on the page, for as
 * long as its owner lives. The browser tells of many changes at once, so this
 * costs one look at the page however much was drawn.
 */
export function onPageChange(look: () => void) {
  const observer = new MutationObserver(look);
  observer.observe(document.body, { childList: true, subtree: true, attributeFilter: ["role"] });
  onScopeDispose(() => observer.disconnect());
  look();
}

/**
 * Whether something may open by itself without interrupting anybody: nobody has
 * typed for five seconds, the text box in use is empty, no call is on, ringing
 * or being joined, and no other dialog, menu or tour is open.
 *
 * Read from the page, where all of those already say what they are, so that
 * nothing has to report to this. It watches only while its owner lives.
 */
export function useQuietMoment(): Ref<boolean> {
  const quiet = ref(false);
  const { isPending: typing, start: typed } = useTimeoutFn(look, 5_000, { immediate: false });

  const textBox = () => {
    const at = document.activeElement as HTMLElement | null;
    return at?.matches(TEXT_BOX) || at?.isContentEditable ? at : undefined;
  };

  function look() {
    const box = textBox();
    const words = box && ("value" in box ? String(box.value) : box.textContent);
    quiet.value = !typing.value && !words?.trim() && !document.querySelector(OPEN);
  }

  // Both, since a phone's keyboard, dictation and pasting may give no keys.
  useEventListener(
    document,
    ["keydown", "input"],
    (event: Event) => {
      if (!isTyping(event as KeyboardEvent)) return;
      typed();
      look();
    },
    { capture: true },
  );
  // Once Vue has drawn: a list may close because the keyboard left its box.
  const lookOnceDrawn = () => void nextTick(look);
  useEventListener(document, "focusin", lookOnceDrawn);
  // Only when the keyboard goes nowhere. On its way to another box it is for a
  // moment in neither.
  useEventListener(document, "focusout", (event: FocusEvent) => {
    if (!event.relatedTarget) lookOnceDrawn();
  });

  // What was typed before this was asked is not known, and somebody in an empty
  // box may just have sent a message and be about to write the next.
  if (textBox()) typed();
  onPageChange(look);

  return quiet;
}
