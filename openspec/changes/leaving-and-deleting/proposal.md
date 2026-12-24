## Why

Nobody can pause or delete their own account. The privacy policy says an admin can erase somebody, but no button or command does it, and the code that would leaves the person's uploaded files behind.

## What Changes

- **Take a break.** Somebody signs out everywhere and goes quiet. Signing in again brings everything back, however long it has been.
- **Delete my account**, keeping what was shared or removing it too. It happens after a wait, and signing in before then cancels it.
- **The wait is a setting.** 30 days unless an admin changes it, from 7 to 90.
- **An admin can start a deletion** for somebody who asked and cannot sign in, with the same wait.
- **Erasing somebody is complete.** Today it leaves their files, and their name or address in many other places.
- **A suspended person is refused at sign-in** whichever way they sign in. Today a passkey or a provider gets a session that then does not work.

## Capabilities

### Modified Capabilities

- `identity/authentication`: taking a break, deleting an account, and what signing in does to each.
- `platform/operations`: the wait as a setting, and deletion started by an admin.

## Impact

- One migration: new columns on `users`, and a small table of held usernames.
- The privacy policy, the hosting guide and the help pages change to match.
- Web and desktop both get it, since both are drawn from `packages/ui`.
