# Your own chat colours and background

Direction approved by Ano on 2026-12-27. Built after the invitation and two-step sign-in repairs, on branch `chat-look`.

## Why
People want a chat that feels like theirs. Today only the accent can be chosen, and it colours one's own messages along with every button.

## What people get (Settings, Appearance, "Chats")
- **Bubbles:** a colour for "Your messages" and one for "Everyone else's". Ready-made colours first, then any colour.
- **Background:** plain, a colour, one of a few built-in patterns, or a picture of their own.
- **How strong the picture is:** a slider, starting partly faded.
- **A small sample chat** that changes as they choose, and "Back to the normal look".

## Rules
- Only the person sees it. It follows their account to their other devices.
- Words stay readable: black or white text is picked for each bubble colour, and links, times, reactions, quotes and code inside a bubble are measured too. Words that sit straight on the background (names, dates, "typing") get a backing where the background is not plain.
- Each colour gets a light and a dark shade, made the way the accent's are.
- High contrast ignores all of it. "Solid" glass and reduced motion are respected: patterns never move.
- Nothing chosen means exactly today's look, in every palette.
- Deleted messages, warnings and the search highlight keep their own look.
- Printing or exporting is unaffected.

## The picture
- JPEG, PNG or WebP, within the baraza's existing upload limits. The server draws it again at a sensible size, which removes hidden details such as the place it was taken.
- Private: only its owner may fetch it. It is not a message, never appears in lists of files, and is not sent to other barazas.
- Replaced or removed means deleted. It goes with the account when that is erased, is counted in the person's storage, and is part of backups and of a copy of one's data.
- Kept on the device so chats open with it at once and offline; forgotten on signing out, like the colours.

## Approaches
- **Chosen: settings on the account, drawn through a few style values** read by the one bubble component and the conversation's ground. Small, and every screen with bubbles follows.
- Only in the browser: simpler, but lost on another device, and pictures would fill browser storage.
- Free styling (own CSS): powerful, and a way to break or fake the screen.

## Not in the first version
A different look for each chat; a look chosen by a channel for everybody; moving pictures; animated or video backgrounds.

## Left to the builder
The ready-made colours and patterns (drawn in styles, no downloads), the picture's size, and names of routes. The first load has little room: load the editing screen and patterns only when needed.

## Settled while planning
- **Shades.** Light mode uses the colour as it was chosen; dark mode the same hue, no lighter than 0.45 (oklch), so a pale colour does not glare at night. Then near-black or near-white text is picked, whichever reads better, and the shade is moved by small steps until that text reads at 4.5:1 even at 85% strength, which is how "edited" and the time left are written. No colour that can be read as a colour is refused.
- **A choice of its own on the server,** beside the three the account already has, so that saving one never touches the other.
- **The picture** is made smaller by the app before sending, which also turns a phone's photo the right way up, and drawn again by the server at up to 2,560 pixels a side. Up to 8 MB as sent.
- There is no "copy of my data" in Baraza yet. When there is one, the picture belongs in it.
