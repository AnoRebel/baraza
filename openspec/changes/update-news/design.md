# "What's new" when an update is ready

Approved by Ano on 2026-12-27.

## Today (read in the code)
- **Desktop:** looks by itself shortly after starting and once a day, unless switched off. When it finds a version it tells nobody: it is seen only by opening Updates. No notes reach that screen; the release page lists the code changes.
- **Web:** a small strip says "A new version is ready", without saying what is new.
- Turning daily checks back on takes effect only after a restart (desktop).

## What people see
A window, "Baraza 0.3 is ready", with a few plain sentences on what is new, grouped as New, Better and Fixed, and "More details" for the rest.
- **Desktop buttons:** "Update now", "Later", "Skip this version". While downloading it shows progress, and then "Restart and update". Copies that cannot update themselves get "Open the download page".
- **Web buttons:** "Reload now", "Later". What was typed is kept.

## When
- Desktop: whenever an automatic check finds a version. With "Only when I ask", it never comes by itself, but checking by hand opens the same window.
- "Later" asks again the next day or at the next start, whichever is first. "Skip" stays quiet until a newer version.
- It waits while somebody is in a call, is typing, or has another window open in the app. If Baraza is hidden in the tray, a notification says so, and the window waits.
- Nothing is ever installed without a yes, as today.
- Web: at most once per version for each visit; no notes, no window: then the strip as today.
- On the web the reader need not have automatic checks: the page always learns of a new version by itself.

## The words
- Written by hand for each release, in English and Swahili, in one file in the project: version, date, and short lines under New, Better, Fixed. A release does not go out without them; the release check says so.
- The same file feeds the desktop's update notice, the web app and the release page, above the list of code changes.
- Somebody who skipped versions sees every version since theirs, newest first.
- Shown as plain text, never as web content. The desktop checks that the words were signed by Baraza, so nobody else can put words there.
- Afterwards, "What's new" stays readable from Help.

## Approaches
- **Chosen: one hand-written file, shown in one shared window** for web and desktop.
- Show the release's list of code changes: no work, but means nothing to most people.
- Open the release page in a browser: takes people out of the app, and is just as technical.

## Settled while planning (2026-12-27, read in Wails 3.2.0 and the release workflow)
- The signed update list Wails writes carries no notes at all, so what the desktop shows as notes today is always empty. The words therefore travel in a file of their own beside it, `baraza-whats-new.json`, published with each release.
- That file is signed by the release with the same update key, over the bytes of the file after a fixed first line naming what it is, so that a signature made for one file can never pass for the other. The desktop checks it with the key it already carries. Words missing, too large or not signed: the window still comes, without them, and says where to read more.
- The project holds one source file; the release puts it in the release page (English, above the list of code changes), in the signed file, and in the web app.
- Web: the new version's file is asked for from the baraza itself, past the kept copy, while the old version is still running.
- The release check refuses to publish when the version has no words in both languages.
- 0.2.0 cannot show this window: the first release with it is announced the old way, the ones after it with the window.
- Changing how often to check takes effect at once, not at the next start.
