# QR codes

Status: approved by Ano on 2026-12-24, with "Code yangu" and "Skani code" in Swahili. The Linux camera and the third repair were added after that.

## What it is for

Somebody at a meetup holds up a phone, others point theirs at it, and they are in the channel. Or two people swap codes and start talking. It must work for people who have never heard of a "server".

**Goals:** join a channel, reach a person, or get onto a baraza without typing. **Not goals:** a contacts list, which Baraza does not have; codes for events, projects and calls; signing in on a phone by scanning a computer, which is worth its own design with the Android app.

**It has failed if** scanning does something before the person has seen what it is, or if a code quietly lets strangers into a private channel.

## Part one: repairs

Built straight after the media work, before notification replies.

- **An invitation link opens a page.** Signed in, it says who the invitation is from and which channel it is for, with **Join**. Signed out, it names only the baraza, offers **Create an account** and **Sign in**, and comes back to the same page afterwards.
- **Signing up with a channel's invitation lets you into the channel.** Today it uses the invitation up and leaves you outside.
- **Signing up accepts an invitation.** Coming from a link fills it in. On a baraza that needs one, there is a box for the link or the short code.
- **An invitation that cannot be used says one thing,** whatever the reason: "This invitation can't be used. Ask for a new one." The server already refuses to say why, so that nobody can test guesses.
- **The two-step screen shows its code,** with the key to type below it.

## Part two: codes to show

Each is the ordinary link, drawn as a QR code, with the name in words above it and **Copy link**, **Save picture** and, where the device has it, **Share** below.

| Code | Where to find it | What the link is |
|---|---|---|
| **My code** | Your own menu, and the scanner | A new short page about you: name, picture and **Message** |
| **Public channel** | The channel's menu, for any member | The channel's own page, which has **Join** |
| **Private channel** | The channel's menu, for those who may invite | An invitation, made when asked for |
| **This baraza** | The People page, for those who may invite | An invitation to the baraza |

- **A private channel's code lasts 7 days** unless another time is chosen: 1 day, 7 days, 30 days, or no end. The screen says "Anyone with this code can join until 31 December".
- **Invitations are listed with Cancel** in the channel's menu. A code is shown once, as now, because the server keeps no copy of it; to show it again, make a new one.
- **An invitation works only while its maker may still invite people.** It stops while they are suspended, banned from its channel, or without the right to invite, and works again once they may. It also stops when somebody else puts them out of its channel, by removing or banning them, until they are a member again. An application is judged by what it was approved for. The list says so. It goes on working if they left the channel themselves, or closed their account.
- **Direct conversations have no code,** with one person or several. They are the people in them, and adding somebody starts another.
- Codes are always dark on white with a clear edge, in every look and in dark mode, so that cameras can read them.

## Part three: scanning

**Scan a code** is beside **New message**, and in the command list. It opens the camera, with **Choose a picture** and **Paste a link** below it.

- **Nothing happens by itself.** A scan shows what was found and one button: **Message Neema**, **Join Wajenzi**, or **Open mybaraza.org**.
- **A code that is not Baraza's** is shown as text, with the full address. It is never opened automatically.
- **The camera stops** as soon as a code is read, or the scanner is closed. Pictures are read on the device and sent nowhere.
- **A phone's own camera works too,** because every code is a link. It opens in the browser, or in the Android app once there is one.

| Where | Camera | Picture or pasted link |
|---|---|---|
| Web, on a phone or computer | Yes, once allowed | Yes |
| Desktop, Windows and macOS | Expected; to be tested | Yes |
| Desktop, Linux | Expected on systems with a recent web view; otherwise the button is not shown | Yes |
| Android app | Yes, when it is built | Yes |

## Between barazas

- **A channel on a connected baraza** opens in the baraza you are signed in to, where you can ask to join as you can today.
- **A baraza you are not on:** the desktop app offers to add it; the web offers to open it.
- **A person on another baraza:** you see their username and their baraza, both read from the link, but cannot message them from yours. Direct messages between barazas do not exist yet. The page says "Neema is on mybaraza.org. To message them, you need an account there, or a channel you are both in."

## Safety

- Somebody's code gives no more reach than searching for them does. Whoever they have blocked, or who their settings keep out, is refused as now.
- Signed out, a person's page shows only the baraza's name and **Sign in**, whether or not that person exists.
- Saying what an invitation is for uses the same limits on guessing, and the same single refusal, as accepting it.
- Previews of invitation links in other apps still name only the baraza, never the channel.

## Approaches

1. **Every code is an ordinary link (chosen).** Any phone's camera can open it, it can be sent as a message, and it still works for people without the app. Links are longer than private codes, which makes the squares slightly denser.
2. **Codes of our own that only Baraza understands.** Smaller squares, but useless to anybody who has not installed it, which is exactly who is being invited.
3. **Show codes, and leave scanning to the phone's camera.** Much less work, and enough on phones. It leaves computers out, and opens the browser instead of the app somebody is already in.

For reading codes, one library is used everywhere, loaded only when the scanner opens. Browsers' own readers are missing from some of them.
- **A baraza that does not say what it is, in the desktop app:** a private or limited one tells a stranger nothing about itself, and so answers like any website. The app says so and offers to add it anyway, for a code, a pasted link and a typed address alike. Nothing is added before that is pressed. Where nothing answers at all, it is not offered.
- **An address that leads to another, in the desktop app:** where a baraza answers there, the app says "example.org leads to www.example.org." and offers to add that one, under its own address. Where that one does not say that it is a baraza either, both are said, and "Add it anyway" adds that one. An address is kept and shown in one form, as a browser writes it, so that a letter of another alphabet is seen (`xn--…`). Only reading follows such an address, and nothing leaves https. A baraza on the list whose address has begun to lead elsewhere is refused with where it leads.

## Words

| English | Swahili |
|---|---|
| My code | Code yangu |
| Scan a code | Skani code |
| Choose a picture | Chagua picha |
| Paste a link | Bandika link |
| This isn't a Baraza code | Hii si code ya Baraza |
| {host} did not say that it is a baraza. It may be a private one, or the address may be wrong. Add it only if you trust whoever gave you the address. | {host} halikujitambulisha kama baraza. Huenda ni baraza binafsi, au anwani si sahihi. Liongeze tu kama unamwamini aliyekupa anwani hii. |
| Add it anyway | Liongeze hata hivyo |
| This invitation can't be used. Ask for a new one. | Mwaliko huu hauwezi kutumika. Omba mwingine. |

## Calls made here

Easy to change now:

1. A private channel's code lasts 7 days by default.
2. Any member can show a public channel's code; private ones follow who may invite.
3. My code uses your username, so it cannot be reset. A resettable one is possible, but your username can be searched for anyway.
4. Repairs come first and do not wait for the rest.

## What is known about the camera on Linux

Checked again on 2026-12-29 with WebKitGTK 2.54.5 and a pretend camera, off-screen. A video often does not begin the first time it is given the camera, which is why its picture did not appear in the earlier check; why that is, is not known. It begins once it is given the camera again, so the scanner does that each second until there is a picture. In the real app the pretend camera's picture then appears.

A real camera has not been tried. If no picture arrives within five seconds, **Choose a picture** and **Paste a link** are still there, as everywhere.
