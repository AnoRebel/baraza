## Why

Until Baraza has loaded, the web and desktop apps show an empty screen. On a slow connection that lasts long enough to look broken.

## What Changes

- A short start screen in both apps: the logo's two speech bubbles come in from either side and meet, with the words "Karibu barazani" ("Welcome to the baraza") under them. It fades into the app.
- It never makes anybody wait, and stands still for people who have reduced or turned off motion.

## Capabilities

### Modified Capabilities

- `clients`: what is shown while the web and desktop apps open.

## Impact

- One file in the shared interface, used by both apps, and a little code for the fade.
- The page itself grows by about 2 KB, most of it the letters of the heading font.
