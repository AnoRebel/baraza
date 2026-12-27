# A splash screen while Baraza opens

Approved by Ano on 2026-12-27.

## Why
Until the application has loaded, the web and desktop apps show an empty ground.

## What people see
1. The logo's two speech bubbles come in from either side and meet, one speaking and the other answering, as people gather at a baraza. Under them the words "Karibu barazani", the same in every language and marked `lang="sw"`.
2. If loading takes longer, they gently breathe.
3. It fades into the application.

## Rules
- It never makes anyone wait: no least time on screen, and the application is not held back for an animation.
- It stays invisible for the first moment, so a fast start shows no flash of it.
- It follows the person's light or dark theme, palette, accent and contrast, which the page's head already sets before anything is drawn.
- With motion reduced or off, the mark stands still and there is no fade.
- One ground colour from the first frame to the application.
- A hard limit takes it away, so that a page that breaks is never left covered.
- It is part of the page itself and asks for no other file.
- It is not read out as content, and takes neither the keyboard nor the pointer once the application is there.
- On desktop it leaves the window's own ground alone, so transparency and blur are as before.
- If the application fails to start, the page says so as it does today.

## Approaches
- **Chosen: Nuxt's own loading template**, `spa-loading-template.html`, one file in the shared layer, for both applications. Nuxt draws it beside the application's root and removes it when the first page is ready.
- A component inside the application: appears only after most of the loading is over.
- A separate window on desktop: slower to open, and does nothing for the web.

## The words
Bricolage Grotesque at weight 650 (SIL Open Font License), already the display face of some looks, cut to the letters needed: about 1.4 KB, inside the page.

## Left to the builder
Exact timings (short), and how the fade is made. Nuxt removes the template at once, so the fade needs a little code; the page itself counts towards the first load, which has about 0.1 KB to spare, so keep both small. The limit changes only by the owner's decision.

## Not included
The splash a phone draws itself for an installed web app, and the Android and iPhone apps' own.
