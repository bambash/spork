# D1330: A new conversation keeps its settings in the tab

Date: 2026-12-23

## Decision

Adds to D99. Before its first message, a conversation has no copy in the daemon. The workbench
keeps its settings and its chosen model in memory, beside the draft of the message. A visit to
another page keeps them. They end with the first message, with another conversation, with a
reload, and when the session ends.

## Why

The draft of the message survives a visit to another page. A person expects the same of the
instructions and of the model that they chose for that message.

## Rejected

- The storage of the browser: instructions are private text, and the browser stores no part of a
  conversation (D89).
- A conversation in the daemon before the first message: the list would hold empty conversations.
