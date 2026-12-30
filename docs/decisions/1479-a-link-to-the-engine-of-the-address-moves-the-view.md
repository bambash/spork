# D1479: A link to the engine of the address moves the view

Date: 2026-12-30

## Decision

Adds to D1429. While the address names an engine, the Engines tab watches the clicks of the window for a link to the same engine. Such a link scrolls to the engine and gives it the focus. When the link leads to the very address of now, the tab stops the click before the router sees it, so the history gets no second entry. A link that changes the version keeps its history entry.

## Why

The move ran only when the engine of the address changed. A **View** link of a notification to the engine that the page already shows added a history entry and moved nothing. The link sits outside the tab, so the tab cannot give it a handler of its own.

## Rejected

- A step back after the router has added the entry: the step is late, and a page can show between the two.
- A handler on the link of the notification: every later link to an engine would need the same handler.
