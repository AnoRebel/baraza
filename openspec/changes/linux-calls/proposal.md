## Why

Calls in the Linux desktop app used to be impossible, and the app said so. Recent versions of its web view (WebKitGTK 2.54.5 on Arch) can now open a call, so the app offers one, but nobody can see or hear the Linux side, and the other person's picture freezes after some seconds.

## What Changes

- **First, with the repairs:** the Linux app says that calls do not work there yet, and to use a browser.
- **Later, after the notification replies:** find out whether calls can be made to work, and if so, make them work and take the message away.

## Capabilities

### Modified Capabilities

- `calls`: what the Linux desktop app offers.

## Impact

- The desktop app's check for calls, the call button's explanation, and the help page.
- The second part may change how every client adds its microphone and camera to a call, so it is tested in all of them.
