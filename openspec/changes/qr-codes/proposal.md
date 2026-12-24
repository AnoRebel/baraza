## Why

Getting somebody into a chat means spelling out an address or a username. Pointing a phone at a square is quicker, and needs no explaining. Two things that should already work do not: an invitation link opens nothing, and the two-step sign-in screen says "Scan the code" without showing one.

## What Changes

- **Repairs, built first:** a page for invitation links, a place for an invitation when signing up, and the missing code on the two-step screen.
- **Codes to show** for a person, a channel and a baraza, each an ordinary link drawn as a QR code.
- **A scanner** inside Baraza, using the camera, a picture, or a pasted link.

## Capabilities

### Modified Capabilities

- `messaging/channels`: inviting people from a channel, and accepting an invitation.
- `identity/authentication`: signing up with an invitation, and setting up an authenticator app.

## Impact

- Two new server routes: what an invitation is for, before it is accepted, and one person by username. No migration.
- Two small libraries: `uqr` to draw codes and `barcode-detector` to read them. Neither may load anything from another company's server.
- The help page changes to match.
