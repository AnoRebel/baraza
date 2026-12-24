## Why

A notification says somebody wrote, and the only thing to do with it is open the conversation. Answering "yes, on my way" should not need that.

## What Changes

- **Reply from the notification**, by typing in it where the system allows, or with a button that opens the conversation ready to type.
- **Mark as read** on a message's notification, and **Decline** on a call's.
- **A reply that cannot be sent is kept.** A notification says so, and the words are waiting in the conversation.
- Desktop app and web. The Android app will use the same server routes when it is built.

## Capabilities

### Modified Capabilities

- `platform/notifications`: what can be done from a notification, and what it needs to carry.

## Impact

- Two new server routes and two new fields in what a push carries. No migration.
- Linux gets its own notifier in the desktop app, because Wails has no typed replies there.
- The help page and the privacy policy's section on notifications change to match.
