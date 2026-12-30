# Desktop notifications for all conversations

Approved by Ano on 2026-12-30.

## Today

The desktop app raises a banner from the live copy of a message, which the server sends only for conversations the app has subscribed to: those opened since it started. It applies the chosen level itself (`UseChoices`), and knows nothing of a status that silences, a chosen summary, or followed threads.

## Approaches

1. **The server tells the person (chosen).** Where `notify` has decided that somebody is to be told, it also sends one private frame to that person's desktop connections. One set of rules.
2. The app subscribes to every conversation. Every message goes to every desktop, and the rules are written twice.
3. The app asks for its notifications now and then. Late, and it asks all day.

## Which side decides

Settled when the connection opens, so that there is one source for each connection and never two banners for a message:

- The app opens `/api/live?notices=1`.
- A server that knows this answers the handshake with the header `Baraza-Notices: 1`, and marks the connection.
- With the header, the app raises message banners from `notice` frames only. Without it, from the live copy of a message, as today.
- A connection that did not ask is never sent a `notice`. Web pages have push.

## The frames

`notice`: message, conversation, its name, direct or not, hosted elsewhere, whether it can be answered, thread, sender's name, words, reason. The words are cut to 1000 characters, since a frame to another node has to stay under 8000 bytes.

`notice.changed`: message, conversation, and either the new words or that it is gone. Sent to those who hold a notification about the message.

A connection whose token may not read channels gets neither.

## When it is sent

- After the notification is stored as new, so once for a message.
- Not to somebody whose status silences, or who chose a summary.
- The window that gathers a burst into one push does not hold it back: the desktop gathers by itself.
- A reply in a thread, while its channel is in front, is not pushed, but is sent as a `notice`: the thread may not be open. The app decides, as it does today.
- The app still checks for itself that the conversation is not in front, and applies "hide the words".

## Not in this change

Taking a notification away when its message is read on another device, or expires. Both are on the list for later.
