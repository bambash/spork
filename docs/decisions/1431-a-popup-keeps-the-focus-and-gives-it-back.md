# D1431: A popup keeps the focus and gives it back

Date: 2026-12-22

## Decision

One popup shows at a time in a narrow window, and on the Chat page. The newest shows.
A popup that has the focus stays shown until the focus leaves it.

Escape closes the popup that has the focus.

When the popup with the focus leaves, the focus goes back to the element that had it
before the popups. If that element is gone, the focus goes to the page title. If the focus
is already somewhere else, it stays there.

On the Chat page, a window of 24rem or less in height shows no popup.

## Why

A person who closes a popup must not lose their place. The focus that was on the message
box or on the bell must come back to it.

The focus must not enter a popup by itself. A focus that moves into a popup can press
a button the person did not mean to press.

In a very short window no place is free for a popup. The bell still counts the
notification, and the live regions still read it.

## Rejected

- **The focus moves to the next popup.** It takes the person out of what they were
  doing, and the focus enters a popup by itself.
- **The popups sit before the main area on every page.** On the Chat page the popup would
  sit behind the whole log for a person in the message box. Other pages would change too.
- **The timer of a hidden popup pauses.** The bell and the list keep the notification.
  A paused timer would show old news later.
