# D1508: A load on demand checks the fit first

Date: 2026-12-23

## Decision

Changes D1459. This decision replaces the sentence of D1459 that says that a load on demand does not
check the fit, and nothing else in D1459. It adds to D115 and D119.

A load on demand that would unload the loaded model checks the fit of the requested model first, with
the launch settings that the load would use. The check comes after the pin and the architecture, and
before the gateway waits for replies. The swap checks again before it stops anything.

Only the label "will not fit" refuses the load. The loaded model then stays. Every other label, and no
label, lets the load go on as before. When no model is loaded, the fit refuses nothing.

The refusal answers 503 `model_load_failed` with the class and the code `model_wont_fit`, with no
`failed_at` and no `Retry-After`. It is not a failed load, so the fleet does not remember it (D42).

The refusal of a load on demand and the refusal of a replacement that a person asks for give the same
reason and the same next step. The step names a shorter context only when the fit finds one that does
not have the label "will not fit".

## Why

A load that fails costs the loaded model a restart, and it cuts the service for every client. The fit
knows some of these failures before the load.

The fit uses the machine reading from before the load of the loaded model. The answer stays the same
while that model is loaded and the settings do not change, so a retry does not help. For the same
reason, a step such as closing other programs helps only after an unload, and the message says so.

With no model loaded there is nothing to protect, and a wrong label would keep a model from loading
that works.

## Rejected

- **409 with the code `model_wont_fit` in the gateway.** Clients read `model_load_failed` for a load on
  demand that did not work, and the class says why (D126).
- **A refusal of "tight" or of a model with no label.** Such a load often works.
- **A mark for 15 minutes, as for a failed load.** The check costs no load, and a mark would keep the
  refusal after the label has changed.
- **The check in the swap alone.** The gateway waits for replies before the swap, up to 30 seconds, and
  holds new requests back from the loaded model.
