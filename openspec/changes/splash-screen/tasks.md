# Splash screen: tasks

Spec: design.md beside this file. Branch `splash-screen`, cut from `dev`.

## Constraints
- The web app's first load has a limit (`apps/web/scripts/payload-budget.ts`) and the page itself counts, gzipped. The splash is inside the page, so it needs either savings elsewhere or a raise the owner approves.
- The page's head already sets theme, palette, accent, motion (`data-motion`), contrast and glass on the root before drawing. Read those; do not read storage again.
- On desktop the window paints its own ground (`translucent.css`, `data-see-through`): the splash must not paint over it.
- Colours come from the existing tokens, with a plain fallback in case the stylesheet is late.

## 1. the splash, web and desktop
Files: create `packages/ui/app/spa-loading-template.html`, `packages/ui/app/plugins/splash.client.ts` (+ test); check that both apps pick up the layer's template, and set `spaLoadingTemplate` in each if they do not; `apps/web/tests/splash.spec.ts`; the size script's comment if a raise is approved.
- [x] 1.1 Failing browser checks: the splash is there before the scripts have loaded (hold them back); it goes once the first page is ready, and nothing is left in the page; it never delays the first page; with motion off it stands still and goes without a fade; with the scripts blocked for good the hard limit takes it away; nothing in it is announced or takes the keyboard; each palette, light, dark and high contrast has readable words.
- [x] 1.2 Build it: bubbles from either side, then "Karibu barazani" (`lang="sw"`), slow breathing if it takes longer, unseen for the first ~150 ms, fade of ~200 ms.
- [x] 1.3 Taps pass through as soon as the fade begins.
- [x] 1.4 Desktop: build, try off-screen, see-through and blur unchanged.
- [x] 1.5 Font licence noted where the project lists the others.
- [x] 1.6 Lint, types, unit tests, size limit, all three browsers.
- [x] 1.7 Record the moving version and show it before merging.
