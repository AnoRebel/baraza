# Replying from notifications

## What it is for

Somebody sees "Asha: are you coming?" and answers without leaving what they were doing. It covers the desktop app and the web. Android follows with its own app and the same rules.

**Not in this change:** quick answers such as "OK" as buttons, reactions, sending files, answering a call from the notification, and changing which messages notify.

## What each place gets

| Where | Reply | Mark as read, Decline |
|---|---|---|
| Desktop, Windows and macOS | Typed in the notification | Yes |
| Desktop, Linux | Typed, where the desktop offers `inline-reply` (KDE and others); otherwise a button that opens the conversation | Yes, where the desktop shows buttons |
| Chrome and Edge | Typed on systems where the browser offers it (announced for Android, Windows and ChromeOS); otherwise a button | Yes |
| Firefox 152 and later | A button that opens the conversation | Yes |
| Safari, older Firefox | None: clicking opens the conversation, as now | No |

Typed replies on the web are not in the standard. The worker asks for one, and a browser that does not know it shows an ordinary button, so nothing needs to detect which browser it is.

## Approaches

1. **One server route that answers a message (chosen).** The client says which message and what was typed. The server puts it in the thread if the message was in one, and sends it to the hosting baraza if the conversation lives elsewhere. Desktop, web and Android each stay small, and cannot disagree about where a reply goes.
2. **Each client chooses between today's three routes.** No server work, but the same decision written three times, and every notification has to carry more.
3. **Always open the application to reply.** Simplest, and not what was asked for.

## Replying

- The reply goes to the same conversation, or the same thread if the message was in one.
- Replying also marks the conversation, or the thread, as read up to that message, and the notification goes away.
- What is typed is sent as any message is: the same limits, blocks, bans and posting restrictions.
- Sending is retried once with the same token, which the server already uses to avoid posting twice. A conversation hosted elsewhere has no token, so it is not retried.
- **If it cannot be sent,** a new notification says "Your reply wasn't sent" and pressing it opens the conversation, or the thread, with the words in the message box. If something was already being written there, the reply goes on a new line after it. Nothing is ever dropped silently, and nothing is sent later without the person knowing.
- An empty reply does nothing except open the conversation.

## When there is no reply box

- Somebody who hides message text in notifications gets no **Reply** and no **Mark as read**: they would be acting on something they cannot see. **Decline** stays, because a call's notification names the caller either way.
- Notifications that are not a message, such as an event reminder, are unchanged.
- A baraza too old to know the new routes answers "not found". The desktop app treats that as a reply that could not be sent.

## Signing in and privacy

- The web worker uses the browser's own session. If the person has signed out, the reply is not sent, and the notification says so.
- The desktop app may hold several barazas. A reply goes to the one the notification came from, which may not be the one on screen.
- Words that could not be sent are kept on the device only, and are forgotten when they are put in the message box or when the person signs out.
- A push still carries no more of the message than now. It gains the thread's identifier and whether a reply may be offered.
- On a locked screen the system decides whether buttons are shown. The help page says that anybody holding an unlocked device can reply.

## Words

| | English | Swahili |
|---|---|---|
| Button | Reply | Jibu |
| Box | Write a reply | Andika jibu |
| Button | Mark as read | Weka kuwa imesomwa |
| Button | Decline | Kataa |
| Failure | Your reply wasn't sent | Jibu lako halijatumwa |
| Failure, second line | Open the conversation to try again | Fungua mazungumzo ujaribu tena |

Where a word already has a translation in the interface, that one wins.

## Calls made here

These were not discussed, and are easy to change:

1. Replying marks the conversation as read.
2. Hiding message text also removes Mark as read.
3. A failed reply waits as a draft rather than being sent by itself later.
4. Linux typed replies come from our own small notifier, not from a change to Wails. If Wails gains them, ours goes.
