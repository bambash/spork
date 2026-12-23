# D1470: Load again on the Chat page sends the message again

Date: 2026-12-23

## Decision

After a load that failed, **Load again** in the place of the reply sends the message again. Spork
loads the model, and the message goes out when the model is ready.

For a draft or an edit, the text is the text of the message box at the press. The button shows only
while a send would load the same model, and, for a draft, only while the box holds text.

If the failed send came from **Send again** or **Try again**, **Load again** sends that message of the
log again, and the message box keeps its text.

The notice on the Models page for a failed model without a row has no **Load again**.

## Why

The person loaded the model to send a message. A load without the message needs a second press
later. One way to send also keeps the questions before a send, such as the one for a pinned model.

A model without a row is not in the library, so a load of it is refused.

## Rejected

- A load that sends nothing: a refusal of that load has no place on the page, and the message waits
  for another press.
- The text of the failed send for a draft: the box can hold another text by then, and the person sees the box.
