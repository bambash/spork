# Spork brand and voice

Spork is a serious tool with a funny name. A spork is one utensil that does two jobs, and
the name is one letter away from the machine it is made for. The brand leans on both
facts and then gets out of the way.

**Line**: The local inference workshoppe for RTX Spark.
**Short line**: One utensil, every model.

Spork is an independent project. It is not made or endorsed by NVIDIA or by any laptop
maker. Product names belong to their owners. Never use another company's logo, colour or
typeface as if it were ours.

## 1. Character

A line cook who is also a careful engineer: calm, dry, exact, generous with what they
know. Distinguished first, playful second.

| Spork is | Spork is not |
|---|---|
| Warm and plain | Cute, loud or chatty |
| Exact with numbers | Vague ("a lot of memory") |
| Wry in small doses | Joking while the user is stuck |
| An editorial page | A neon gamer panel or a purple-gradient AI dashboard |

## 2. Voice

1. **Say the literal thing first.** A flourish may follow. It is short.
2. **Controls are literal verbs**: Load, Unload, Download, Install, Undo. A button never
   says "Fire it up".
3. **Numbers carry units and a reference**: "19.6 GB of 96 GB GPU memory".
4. **An error says what happened, why, and what to do next.** No "Oops". No blame.
5. **No exclamation marks. No emoji.**
6. **Kitchen words live in**: page straplines, empty states, status lines, success
   notices. **They never appear in**: errors, confirmations before something is removed
   or changed, settings labels, CLI output meant for scripts.
7. **Plain speech** is a setting. It replaces every flavoured string with the literal
   one. Every flavoured string therefore has a literal twin in the string table.

### Vocabulary

| Literal | Flavoured | Where the flavour may show |
|---|---|---|
| Loaded models | Now serving | Home, the pass |
| Nothing is loaded | The kitchen is closed | Empty state |
| Model is ready | Order up | Success notice |
| Unloaded when idle | 86'd after 15 minutes idle | Status line |
| Models on this machine | The pantry | Models strapline |
| Catalog | The menu | Discover strapline |
| Downloads | Deliveries | Discover section |
| Launch settings | Recipe | Everywhere (this one is also the literal term) |
| Conversion | Prep | Everywhere (also the literal term) |
| Request log | Tickets | Serve section |
| Benchmark | Taste test | Bench strapline |
| Doctor | Health inspection | Doctor strapline and grade card |
| Settings | House rules | Settings strapline |
| Fits in memory | Fits on the plate | Fit label tooltip |

Two flavoured terms are also the literal terms: **recipe** and **prep**. They are short,
exact, and need no translation.

## 3. Look

The idea: **an enamel-and-steel kitchen, printed like a good menu.** Paper, ink, thin
rules, one warm metal accent. Dense where the data is, quiet everywhere else.

### 3.1 Colour

Colours are defined as tokens in OKLCH. Components use tokens, never raw values. Text
meets WCAG AA (4.5:1) and controls meet 3:1 in both themes.

| Token | Linen (light) | Cast iron (dark) | Use |
|---|---|---|---|
| `--paper` | warm off-white | warm near-black | Page |
| `--surface` | lighter paper | raised iron | Cards, tickets |
| `--ink` | soft black | warm white | Text |
| `--ink-2` | grey-brown | muted linen | Secondary text |
| `--rule` | hairline | hairline | Borders and rules |
| `--copper` | burnt copper | bright copper | The mark, live activity, one emphasis per view |
| `--basil` | green | green | Good |
| `--saffron` | amber | amber | Caution |
| `--beet` | red | red | Failure, destructive action |
| `--slate` | blue-grey | blue-grey | Information, links |

Rules:

- **Copper is rare.** It marks the brand, something live, or the one thing to look at.
  A view with copper everywhere has none.
- Status colours always come with a word or an icon. Colour alone carries no meaning.
- No gradients for decoration. No glow. No glass.
- Both themes are first class. Cast iron is tuned for OLED: large areas are near-black
  and nothing bright stays in one place.

### 3.2 Type

| Role | Face | Notes |
|---|---|---|
| Display | Fraunces (variable) | Page titles, the inspection grade, large numbers. Lining numerals. Used sparingly. |
| Text and UI | Atkinson Hyperlegible Next | Everything people read and click. Clear 0/O and 1/l/I. |
| Data and code | Atkinson Hyperlegible Mono | Numbers in tables, IDs, command lines, logs. Tabular numerals. |

All three are open-licensed and ship inside the app. No font is loaded from the network.

### 3.3 Shape and signature elements

- **The ticket.** A loaded model and a request are tickets: a card with a perforated top
  edge, a monospaced number, and a short status. Tickets hang on **the pass**, the strip
  at the top of the window that shows what is being served on every page. Only real
  orders are tickets. Do not use the shape for decoration.
- **The plate.** Memory is a plate: one bar per limit (GPU share, Windows RAM), divided
  into what each thing uses, with hatching for memory that is reserved or locked. It reads
  like a ruler, with numbers at the ends.
- **The grade card.** The Doctor result is a framed card with a large serif letter and the
  date, like a restaurant inspection notice.
- **The pilot light.** A small copper mark that moves only while tokens are generated.
- Corners are slightly rounded (4 to 6 px). Lines are one pixel. Shadows are short and
  rare. Charts are drawn like print: ink lines, hatched fills, no gradient areas.

### 3.4 Icons

One stroke weight, round caps, a 20-pixel grid, drawn for Spork. Control icons are plain
(load, stop, copy, download). Brand icons are few: the spork, the plate, the ticket, the
flame.

### 3.5 Motion

Short and functional: 120 to 200 ms, ease-out. Motion shows cause and effect (a ticket
arrives on the pass) and live work (the pilot light). Everything respects the system's
reduced-motion setting. Nothing loops for decoration.

## 4. The mark

A spork seen from above, tilted 20 degrees: a round bowl that ends in three short tines,
on a plain handle. A four-point spark sits off the tip of one tine. It works in one
colour at 16 pixels. The spark may be copper; the rest is ink.

## 5. Check before you ship a screen

- Could this screen belong to any other AI product? If yes, it is not finished.
- Is there more than one copper element competing for attention?
- Does every flavoured string have a literal twin, and does plain speech show it?
- Does it read correctly with no colour (greyscale) and with a screen reader?
- Is every number given a unit and a reference?
- Does it hold up at 1280 by 720 and at 200 percent zoom?
