## Purpose

Defines the Baraza web application — an installable, offline-tolerant progressive web app built for mid-range phones on metered mobile data, since that is how most people on a baraza will reach it.

## Requirements

### Requirement: Installable progressive web app

The web application SHALL be installable to a device home screen, presenting an application manifest with icons, name, theme, and standalone display.

Installation MUST be offered without obstructing users who do not want it, and the offer MUST be dismissible and not repeated indefinitely.

#### Scenario: Application is installable

- **WHEN** a user visits the application in a browser supporting installation
- **THEN** the application is installable to the home screen and launches in standalone display

#### Scenario: Install prompt is dismissible

- **WHEN** a user dismisses the install prompt
- **THEN** it is not shown again for a documented period

### Requirement: Update handling

When a new version of the application is available, the user SHALL be informed and able to update without losing unsent input.

The application MUST NOT reload itself and discard the user's work without their action.

#### Scenario: User is offered an update

- **WHEN** a new version is available
- **THEN** the user is shown a non-blocking prompt offering to reload

#### Scenario: Unsent input survives an update prompt

- **WHEN** an update becomes available while a user is composing a message
- **THEN** their draft is preserved and not discarded by the update

### Requirement: Offline tolerance

The application SHALL remain usable when connectivity is lost, keeping previously loaded conversations readable and clearly indicating that it is offline.

What is kept to read offline, and messages somebody was writing, belong to that person. They MUST be removed from the device when the person signs out, when the server says that their session has ended, and before somebody else is let in. A server that is busy, failing or out of reach has not said so. Messages waiting to be sent MUST stay until their author can send them, and MUST NOT be sent by or shown to anybody else.

The words of the interface MUST be kept with the application, in every language it has, for as long as the application itself is kept. They MUST be those of the version that is running, and change when it does.

Real-time and interactive paths MUST always reach the network and MUST NOT be served from a cached application shell.

#### Scenario: Previously loaded content remains readable

- **WHEN** connectivity is lost
- **THEN** conversations the user has already loaded remain readable
- **AND** the application shows that it is offline

#### Scenario: Opened offline after a long time

- **WHEN** an installed application is opened without a connection, however long after the last visit
- **THEN** its interface is in words, in the language the person uses, including one changed to while offline

#### Scenario: A new version waiting

- **WHEN** a new version has arrived and the one before is still running
- **THEN** the interface keeps the words of the version that is running, until the new one takes over with its own

#### Scenario: A server in the middle of an upgrade

- **WHEN** a new version arrives and the server answers for its words with anything else
- **THEN** the new version is not installed, the one running goes on with its own words, and installing is tried again later

#### Scenario: Real-time paths are never served from cache

- **WHEN** the application is offline
- **THEN** requests to interactive and real-time endpoints are not answered from the cached application shell

#### Scenario: A session that ended by itself

- **WHEN** the application is opened and the server says that the session has ended
- **THEN** the kept conversations and unfinished messages are gone from the device, and messages waiting to be sent are still there for their author

#### Scenario: A server that is busy

- **WHEN** the application is opened and the server asks it to wait, or fails
- **THEN** the person stays signed in and nothing kept is removed

#### Scenario: Composed messages are not silently lost

- **WHEN** a user sends a message while offline
- **THEN** the message is retained and marked as pending
- **AND** it is sent when connectivity returns, or the user is told it failed

### Requirement: Low-bandwidth operation

The application SHALL minimise data use. Its code and its words SHALL be sent compressed to a browser that accepts that. Media MUST NOT be downloaded at full size for display in a timeline, and the initial load MUST be bounded by a documented budget enforced in continuous integration.

Users MUST be able to choose when photos, videos, audio and link previews download by themselves: always, not on mobile data, or never. Not on mobile data SHALL be the default, and a device asking to save data MUST count as being on mobile data. The choice SHALL be kept on the device, and one conversation can be given its own, or go back to the general one.

Where media does not download by itself, a placeholder with its name, its size and a way to download it MUST take its place, or for a link a way to show its preview. Nothing of it, reduced-size previews included, may be requested before it is asked for. Where the browser does not report the type of its connection, the default SHALL download as always does, unless the device asks to save data, and the setting MUST say that the device cannot tell.

#### Scenario: Initial load stays within budget

- **WHEN** the application is loaded for the first time on a cold cache
- **THEN** the transferred payload is within the documented budget
- **AND** continuous integration fails if a change exceeds it

#### Scenario: User limits automatic media

- **WHEN** a user disables automatic media loading
- **THEN** media is represented by a placeholder and fetched only when the user requests it

#### Scenario: One conversation has a choice of its own

- **WHEN** a user whose general choice is never sets one conversation to always
- **THEN** media in that conversation downloads by itself, and in the others it still waits to be asked for

#### Scenario: The device cannot tell

- **WHEN** a browser does not report the type of its connection
- **THEN** media downloads by itself under the default
- **AND** the setting says that the device cannot tell when it is on mobile data

#### Scenario: Repeat visits are cheap

- **WHEN** a returning user opens the application
- **THEN** unchanged application assets are served from cache rather than re-downloaded

### Requirement: Reading back in the client

The conversation view SHALL load older messages as the reader scrolls up, to the first one, keeping what they are reading where it is on the screen. Going to a message that is not loaded — from a search result, a pin, a notification or a file — SHALL open the conversation around it, with a control that returns to the latest messages. While an old part is shown, a new message MUST be counted on that control and MUST NOT be added below a gap.

When the message no longer exists, or the reader may not see it, the client MUST say that it is no longer there and leave the view as it was.

#### Scenario: Scrolling up keeps the place

- **WHEN** a reader scrolls up and older messages load
- **THEN** the message they were reading stays where it was on the screen

#### Scenario: A search result far back

- **WHEN** a reader opens a search result older than the messages loaded
- **THEN** the conversation opens on that message, and "Back to latest" returns to the newest

#### Scenario: A message arrives meanwhile

- **WHEN** a message arrives while the reader is at an old part of the conversation
- **THEN** the control says that there is one new message, and the view does not move

#### Scenario: The message has gone

- **WHEN** a reader goes to a message that does not exist, or that they may not see
- **THEN** they are told it is no longer there, and the view stays where it was

### Requirement: Media and files beside the conversation

Every channel and direct conversation SHALL offer its members a panel listing the files shared in it, newest first and grouped by month, with a filter by type, loading more as it is scrolled. It SHALL take the place a thread opens in, so that one of the two shows at a time, and MUST fill the screen on a phone.

Each file SHALL open in place, and SHALL offer to go to its message, to reply to it in its thread, to download it, and to delete it where the reader may. Media marked sensitive MUST stay covered until the reader uncovers it. The panel MUST say that files on messages that disappear once read are not listed, MUST say when the list is empty, and MUST tell somebody who has been removed from the conversation so in place of the list. Before opening, saving or going to a file, the client MUST find out whether it is still there.

#### Scenario: Going to a file's message

- **WHEN** a reader chooses "Go to message" for a file sent long ago
- **THEN** the conversation moves to that message and the list stays open beside it
- **AND** on a phone the list closes to show the message

#### Scenario: Replying to a file

- **WHEN** a reader chooses "Reply" for a file
- **THEN** its message's thread opens, ready to write in

#### Scenario: Somebody is removed while the list is open

- **WHEN** a person is removed from the channel whose files they are looking at
- **THEN** the panel says that they are no longer in the conversation

#### Scenario: A file whose message has gone

- **WHEN** a reader opens a file whose message was removed since the list was read
- **THEN** the file does not open, it leaves the list, and the reader is told why

### Requirement: Your files, and the server's storage

Settings SHALL have a tab listing the person's own files with the space they use, against their limit if there is one, in which they can delete one file or several at once. Before deleting, the client MUST say how much space comes back, that the messages stay, and, where it applies, that copies sent elsewhere keep the space in use or that other servers may keep theirs. A file that could not be deleted and may be tried again MUST stay selected. A scheduled message's file and an event's cover SHALL lead to where they can be changed rather than being offered for deletion.

People holding `server.configure` SHALL have a page for the server's storage, by conversation and by person. A file they may not see MUST be shown as having its name hidden, with the reason on request, and removing files MUST ask for a reason first.

#### Scenario: Deleting two files

- **WHEN** a person selects two files, and confirms after being told how much space it frees
- **THEN** both leave the list, and the space used goes down there and where files are attached

#### Scenario: One could not be deleted

- **WHEN** one of several files could not be deleted because the server could not be reached
- **THEN** the person is told, and that file stays selected

#### Scenario: Removing a file nobody named

- **WHEN** an administrator removes a file shown as "Name hidden" and gives a reason
- **THEN** the file leaves the list, and the audit log shows the removal with that reason

### Requirement: Attachment viewing

The client SHALL display an attachment's content in place rather than requiring a download, for every type it can render: images, animated images, video, audio, and PDF documents.

A viewer MUST open from the conversation without navigating away from it, MUST be dismissable by keyboard as well as by pointer, and MUST allow moving between the attachments of one message without closing and reopening.

An attachment the client cannot render MUST still show its name, size and type, and offer to download it, rather than showing an error or an empty frame.

Rendering MUST NOT grant uploaded content the privileges of the application: an attachment is displayed in a context that cannot reach the application's session, storage, or other attachments.

#### Scenario: An image opens in place

- **WHEN** a participant selects an image attachment
- **THEN** it is displayed at full size over the conversation
- **AND** dismissing it returns to the conversation where it was

#### Scenario: Video and audio play without downloading

- **WHEN** a participant plays a video or audio attachment
- **THEN** playback begins without first downloading the whole file

#### Scenario: A document is readable in place

- **WHEN** a participant opens a PDF attachment
- **THEN** its pages are displayed without leaving the application

#### Scenario: Several attachments are navigable

- **WHEN** a message carries more than one viewable attachment
- **THEN** a participant can move between them from within the viewer

#### Scenario: An unviewable file degrades gracefully

- **WHEN** an attachment's type cannot be rendered
- **THEN** its name, size and type are shown with the option to download it

#### Scenario: The viewer is dismissable by keyboard

- **WHEN** a participant presses the dismiss key
- **THEN** the viewer closes and focus returns to where it was opened from

### Requirement: Upload feedback

The client SHALL show the progress of an upload while it is in flight, and MUST let the person cancel it before it completes.

Progress MUST be reported from the transfer itself rather than simulated, and a failed upload MUST say why and offer to retry without the person selecting the file again.

An upload MUST NOT block the conversation: a participant can continue reading and writing while a file is transferring.

#### Scenario: Progress reflects the transfer

- **WHEN** a file is uploading
- **THEN** the proportion transferred is displayed and advances as the transfer does

#### Scenario: An upload can be cancelled

- **WHEN** a participant cancels an upload in flight
- **THEN** the transfer stops and nothing is attached

#### Scenario: A failure is explained and retryable

- **WHEN** an upload fails
- **THEN** the reason is shown
- **AND** the participant can retry without selecting the file again

#### Scenario: A refused file says which limit it broke

- **WHEN** the server refuses a file for exceeding a limit
- **THEN** the client states which limit and what the file was

#### Scenario: The conversation stays usable

- **WHEN** an upload is in flight
- **THEN** the participant can still read and send messages

### Requirement: Confirmation before destructive actions

An action that destroys something a person cannot recover SHALL require a distinct confirmation before it happens, and the confirmation MUST name what is about to be lost.

Confirmation MUST NOT be the default-focused choice, so that a reflexive keypress cannot complete a destruction, and the confirming control MUST be visibly distinct from the one that cancels.

An action that is reversible — leaving a channel, muting, hiding — MUST NOT demand confirmation, because a prompt on everything trains people to dismiss prompts without reading them.

#### Scenario: Deleting a message is confirmed

- **WHEN** a participant deletes a message
- **THEN** they are asked to confirm
- **AND** the message is named or shown in the prompt

#### Scenario: Cancelling leaves everything intact

- **WHEN** a participant dismisses a confirmation
- **THEN** nothing is destroyed and the interface returns to where it was

#### Scenario: A reflexive keypress does not destroy

- **WHEN** a confirmation appears
- **THEN** the destructive choice is not the one a plain Enter or Escape activates

#### Scenario: Reversible actions are not interrupted

- **WHEN** a participant takes an action they can undo
- **THEN** no confirmation is required

### Requirement: Contextual actions

A message, attachment, conversation and person SHALL each offer their available actions from a context menu, opened by right-click with a pointer and by a long press on a touch screen.

Every action reachable from a context menu MUST also be reachable another way, so that the menu is a shortcut and never the only route.

A context menu MUST close on Escape and on a click outside it, MUST be navigable by keyboard, and MUST NOT offer an action the person is not permitted to take.

#### Scenario: A message offers its actions

- **WHEN** a participant opens the context menu on a message
- **THEN** the actions available to them on that message are listed

#### Scenario: Long press opens the menu on a touch screen

- **WHEN** a participant presses and holds a message on a touch screen
- **THEN** the same menu opens

#### Scenario: Unavailable actions are absent

- **WHEN** a participant opens the menu on someone else's message
- **THEN** actions they are not permitted to take are not shown

#### Scenario: The menu is dismissable

- **WHEN** a context menu is open and the participant presses Escape or clicks away
- **THEN** the menu closes and nothing is acted on

#### Scenario: Actions remain reachable without the menu

- **WHEN** a participant does not use the context menu
- **THEN** every action it offers is still reachable

### Requirement: Touch interaction

The client SHALL be operable by touch throughout, and every action available with a pointer MUST be available with a finger.

Interactive targets MUST be large enough to hit reliably, and an action that depends on hovering MUST have a touch equivalent, since a touch screen has no hover.

A swipe gesture MAY offer a shortcut to a common action, and where one does, it MUST be discoverable another way and MUST NOT be the only route to that action.

#### Scenario: Hover-only actions have a touch route

- **WHEN** an action is revealed by hovering with a pointer
- **THEN** a touch user can reach the same action

#### Scenario: Targets are large enough

- **WHEN** the interface is used on a touch screen
- **THEN** interactive targets meet the documented minimum size

#### Scenario: A swipe is a shortcut, not a requirement

- **WHEN** a swipe gesture performs an action
- **THEN** that action is also reachable without gesturing

### Requirement: Responsive layout

The application SHALL be usable on screens from small phones to large desktops, with all functionality reachable at every supported size.

Touch targets MUST be adequately sized, and no capability may be desktop-only.

#### Scenario: Small screen retains full function

- **WHEN** the application is used on a small phone screen
- **THEN** every capability remains reachable, with navigation adapted to the size

#### Scenario: Layout adapts without horizontal scrolling

- **WHEN** the viewport is resized across supported sizes
- **THEN** content reflows without the page scrolling horizontally

### Requirement: Theming

The application SHALL support light and dark themes, follow the operating system preference by default, and allow the user to override it.

The chosen theme MUST be applied before first paint so no flash of the wrong theme occurs, and operators MUST be able to customise branding without modifying application source.

#### Scenario: No theme flash

- **WHEN** a user with a dark theme preference loads the application
- **THEN** the correct theme is applied before first paint

#### Scenario: User override persists

- **WHEN** a user selects a theme explicitly
- **THEN** that choice persists across sessions and overrides the system preference

#### Scenario: Operator branding requires no code change

- **WHEN** an operator configures branding through supported configuration
- **THEN** the application reflects it without rebuilding from modified source

### Requirement: Accessibility

The application SHALL be operable by keyboard alone, expose semantics to assistive technologies, and meet documented contrast requirements.

Accessibility MUST be verified automatically, and regressions MUST fail continuous integration.

#### Scenario: Keyboard operation

- **WHEN** a user navigates using only the keyboard
- **THEN** every interactive element is reachable and operable, with a visible focus indicator

#### Scenario: New content is announced

- **WHEN** a message arrives in the conversation being viewed
- **THEN** assistive technologies are informed without stealing focus from the user's current position

#### Scenario: Accessibility regression fails the build

- **WHEN** a change introduces a detectable accessibility violation
- **THEN** continuous integration fails and names the violation

### Requirement: Personal controls

Every capability the server offers a person about their own experience SHALL have a control in the client: starting a direct conversation with one or several people, how much to hear from each conversation and muting it, pinning and ordering conversations, reviewing and changing scheduled messages, setting a status with a note and an expiry, appearing offline, turning off the typing indicator, and managing personal API tokens.

Each control MUST be reachable from the keyboard, MUST carry an accessible name, and MUST show its result at once and restore the previous state, with an explanation, when the server refuses.

#### Scenario: Group direct message

- **WHEN** a user chooses several people in the new-message dialog
- **THEN** the conversation between exactly those people opens, and the sidebar shows it with each person's face and a count

#### Scenario: Muting from the sidebar

- **WHEN** a user mutes a conversation from its menu in the sidebar
- **THEN** the conversation is dimmed and its unread count is not shown, immediately and on every device

#### Scenario: Refused change is put back

- **WHEN** the server refuses a pin, a mute or a status change
- **THEN** the interface returns to what it showed before and says the change was not made

#### Scenario: Token secret shown once

- **WHEN** a user creates an API token
- **THEN** its secret is shown once with a way to copy it, and is not retrievable afterwards

### Requirement: Internationalisation

The application SHALL support translation of all user-facing text, with English and Swahili provided.

People MUST be able to choose the language themselves, in settings and wherever nobody is signed in yet. Each language MUST be written in its own. A choice MUST apply at once, without loading the application again, MUST reach its other windows, and MUST be kept on the device. Only what somebody chose counts as a choice.

For somebody who has not chosen, the language SHALL be the first of their device's languages that the application has, whatever the country, and MUST follow the device when that changes. The server's configured default MUST be used where the device has neither, and English where that is not one the application has. The first words drawn MUST already be in the device's language.

Dates, times and how long ago something was MUST be in the language spoken, day before month before year and on a 24-hour clock in each. What is sent to the server MUST NOT depend on the language. The language marked as chosen MUST be the one spoken: where its words cannot be had it is not marked, and choosing it again tries again.

#### Scenario: Swahili is available

- **WHEN** a user selects Swahili
- **THEN** the interface is presented in Swahili and the choice persists

#### Scenario: A device in Swahili

- **WHEN** somebody who has not chosen opens the application on a device whose first known language is Swahili
- **THEN** the interface is in Swahili from the first words drawn, whatever the server's default is

#### Scenario: A device that speaks neither

- **WHEN** somebody who has not chosen opens the application on a device with neither English nor Swahili
- **THEN** the language is the server's configured default, once the server has answered, until they choose otherwise

#### Scenario: Choosing before signing in

- **WHEN** somebody chooses a language on the sign-in page
- **THEN** the page changes to it, keeping what they had typed, and it is still used after they sign in

#### Scenario: Dates in Swahili

- **WHEN** somebody who uses Swahili reads a conversation from an earlier day
- **THEN** the day above its messages is in Swahili, such as "Jumanne, 8 Septemba"

#### Scenario: Untranslated text falls back

- **WHEN** a translation is missing for the selected language
- **THEN** the English text is shown rather than an empty string or a raw key

### Requirement: Guided onboarding

The application SHALL provide guided tours introducing its main areas, since users are arriving from other messaging tools.

Tours MUST be skippable, resumable, and MUST NOT block use of the application. Which tours an account has finished or skipped, and how far it read in one it left, SHALL be kept on the account, so that every device answers the same.

There SHALL be three: a first tour of the main areas, a second, of at most three steps, to the files of a conversation, and a third, of at most three steps, to scanning a code, one's own code and how chats look. The second SHALL be offered on opening a conversation, to every account whose first tour is finished or skipped, whenever that was, and MUST NOT follow the first until another conversation is opened. The third SHALL be offered to every account whose first two are finished or skipped, and MUST NOT follow the second until another screen is opened. None SHALL be offered while a message is being written, during a call, or while a dialog, menu or panel is open. A step whose target is not on the screen SHALL be passed over. The first SHALL wait for a sidebar somebody has put away, and be offered when they bring it back. Something opened by using what a tour points at SHALL keep the keyboard.

#### Scenario: First-time user is oriented

- **WHEN** a user signs in for the first time
- **THEN** they are offered a guided tour of the main areas

#### Scenario: Tour is skippable and does not recur

- **WHEN** a user skips or completes a tour
- **THEN** it is not presented again unless they request it

#### Scenario: Somebody who had the first tour before there was a second

- **WHEN** a user whose first tour was finished or skipped in an earlier version opens a conversation
- **THEN** they are offered the tour to files, once, and not the first again

#### Scenario: Somebody who had the first two tours before there was a third

- **WHEN** a user whose first two tours were finished or skipped in an earlier version opens Baraza
- **THEN** they are offered the tour to codes, once, and neither of the others again

#### Scenario: Something is going on

- **WHEN** a user has begun a message, is in a call, or has a dialog, menu or panel open as a tour would be offered
- **THEN** it is not offered then, and is offered at the next screen it is about

#### Scenario: A target that is not on the screen

- **WHEN** a tour is given on a phone, where the sidebar is put away and the files are in the conversation's menu
- **THEN** the step about files points at the menu, and the step pointing into the sidebar is passed over

#### Scenario: Tour does not block

- **WHEN** a tour is active
- **THEN** the user can still interact with the application normally, and using what the tour points at takes the tour down

### Requirement: Composing formatted messages

The message box SHALL remain a plain text field in which formatting is the Markdown people type. It SHALL offer keyboard shortcuts that wrap the selection — bold, italic, strikethrough, inline code and a code block — that unwrap text already wrapped, and that are listed in the keyboard reference. It SHALL offer an optional row of formatting buttons, off by default, whose visibility is remembered as an interface preference, and a short reference to the syntax.

Enter SHALL send and Shift-Enter SHALL start a new line, except inside a code block that has been opened and not closed, where Enter MUST start a new line. Editing a message in place MUST keep its lines.

#### Scenario: A shortcut wraps the selection

- **WHEN** somebody selects a word and presses the bold shortcut
- **THEN** the word is wrapped in `**` and stays selected, and pressing it again unwraps it

#### Scenario: Enter inside an open code block

- **WHEN** somebody has typed an opening fence and presses Enter
- **THEN** a new line starts and nothing is sent, and after the closing fence Enter sends
