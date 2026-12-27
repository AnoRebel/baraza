# Chat colours and background: tasks

Spec: design.md beside this file. Branch `chats-replies-codes`, first of three changes on it.

## Constraints
- Nothing chosen looks exactly as today, in every palette and both of light and dark.
- `:root[data-contrast]` ignores all of it, in the stylesheet itself.
- Words at 4.5:1 or better on every bubble colour, those at 85% strength included.
- The web's first load may not pass 228 KB, with 227.6 used: colours, patterns, the settings part and what applies them load with the conversation or the settings, never before.
- Every word on screen in English and Swahili, plain. Swahili: messages are "ujumbe", never "jumbe"; Baraza takes "li-"; no "sasisha".
- The picture is private: no address that works without its owner's session, no shared cache (`Cache-Control: private`), never in a list of files, never sent to another baraza, and never in a log.
- Tests: only what a change touches, Chromium only, under ten minutes.

## Words
| English | Swahili |
|---|---|
| Chats | Mazungumzo |
| Your messages | Ujumbe wako |
| Everyone else's | Ujumbe wa wengine |
| Background | Mandhari |
| Plain / A colour / A pattern / Your picture | Kawaida / Rangi / Michoro / Picha yako |
| Choose a picture | Chagua picha |
| How clearly the picture shows | Picha ionekane kiasi gani |
| Only you see this. | Wewe tu ndiye unayeona hili. |
| Back to the normal look | Rudisha mwonekano wa kawaida |

## Review focus
- Somebody signs out and another person signs in on the same browser: neither the colours nor the picture of the first is seen, not even for a moment, nor given to a page that asks for its address.
- Two quick choices, a slow server, and a page closed at once: the last choice wins, here and on the account.
- A picture that claims to be huge, is not a picture, is cut short, or moves: refused in words, and what was there before stays.
- A light picture in dark mode and a dark one in light mode: names, dates and "typing" are still readable.
- The baraza cannot be reached: the chat opens with the kept colours and picture, or plainly, never with a broken one.

## Task 1: what is kept
Files: migration `000459_chat_look`; `server/internal/db/queries/users.sql`; `server/internal/attachments/background.go`; `server/internal/httpapi/chatlookroutes.go`; tests beside them; `routes.go`, `documentation.go`; `internal/backup/{export,restore}.go`; `internal/rooms/erasure.go`; `StorageByPerson`.
Produces, on `users`: `chat_look JSONB NOT NULL DEFAULT '{}'`, `chat_background_key TEXT`, `chat_background_type TEXT`, `chat_background_size BIGINT`, with the avatar's kind of trigger queueing a replaced file for deletion.

    GET /api/me/preferences/chats -> ChatLook      PUT the same, whole
    PUT /api/me/chat-background   bytes, or {"image": base64} as the avatar -> {"url"}
    DELETE /api/me/chat-background -> 204
    GET /api/me/chat-background/:token -> the picture, to its owner only

    ChatLook { mine, others: colour or ""; background: "" | "colour" | "pattern" | "picture";
               colour: colour or ""; pattern: "" | "dots" | "lines" | "waves" | "weave";
               strength: 10–100, 40 when never chosen; picture: url or "", which PUT ignores }

- [ ] 1.1 Failing tests: what was put comes back; each field refused by name when unknown; "picture" with none stored is refused; the picture is redrawn at 2,560 or less, holds no EXIF, and has a new address each time; somebody else, and nobody signed in, get 404 for its address; replaced, removed and an erased account queue the file; too large, not a picture and an impossible size are refused and leave the old one; an account's stored size counts it; a backup and its restore carry it.
- [ ] 1.2 Build it. `GenerateThumbnail` gains a size rather than a copy of itself. Run the migration down and up.

## Task 2: how it is drawn
Files: create `packages/ui/app/lib/chat-look.ts`, `packages/ui/app/composables/useChatLook.ts`, `packages/ui/app/assets/css/chat-look.css`, tests; change `ui/bubble/index.ts`, `ChatRoom.vue`, `ThreadPanel.vue`, `TimelineMessage.vue` and the parts that put words straight on the ground, `useAppearanceSync.ts`, `lib/theme.ts` (`forgetColours`), `packages/types`; web: `service-worker/sw.ts`, `keptAttachments.ts`; desktop: `internal/api/mediahandler.go`.
Produces: `bubbleShades(colour): { light: Shade; dark: Shade } | null` with `Shade { ground, text }`; `useChatLook(): { look, set(change), setPicture(blob), removePicture(), reset() }`, kept in `localStorage` under `baraza-chats`.
- [ ] 2.1 Failing tests: 1,000 colours across the whole range, black, white and mid-greys among them, all read at 4.5:1 at 85% strength in both shades; nothing chosen sets no style at all; the last of two quick choices is what is sent; signing out forgets colours and picture; the bubble's own parts (a link, code, a quote, buttons, a private answer, "edited") are measured in the browser on a pale, a dark and a mid colour; high contrast shows none of it.
- [ ] 2.2 Build it with style values read by the one bubble component. Deleted messages, warnings and the search highlight keep their look. Words on the ground get a backing only when the background is not plain. The picture stays still while the conversation scrolls, and so do the patterns, drawn in styles from the palette's own colours.
- [ ] 2.3 The picture on the desktop (its media handler, with the address written again as an attachment's is) and offline on the web (with the kept files, dropped with them).

## Task 3: choosing it
Files: create `packages/ui/app/components/ChatLookChooser.vue`, its test, `apps/web/tests/chat-look.spec.ts`; change the appearance page, the desktop's appearance window and dialog where they hold `AppearanceChooser`, both locales, `docs/using-baraza.md`, `docs/privacy-policy.md`, `whats-new.json`.
- [ ] 3.1 Failing tests: eight ready-made colours and any other, each with a spoken name; the sample chat shows both sides, a date and a name, and changes at once; the four backgrounds; a picture is made smaller and upright before it is sent, and one that cannot be read says so; the slider by keyboard; "Back to the normal look" asks nothing and undoes everything, the picture too; the same choices after signing in elsewhere; accessibility in light, dark and high contrast.
- [ ] 3.2 Build it.
- [ ] 3.3 Guide and privacy page, a line under "new" for 0.3.0 in both languages, and any picture of the appearance page that changed. Look at the result yourself in light and dark, on a phone's width too.
