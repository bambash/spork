# Spork brand and voice

Spork is a serious tool with a funny name. One utensil does two jobs. The name also sits
one letter from Spark, the first machine it serves. Lead with the facts. Keep the kitchen
joke small.

**Line**: Run Basalt on RTX Spark and RTX Blackwell.
**Short line**: One utensil, every model.

The line and the title of the site name RTX Blackwell with no system beside it. Every other
text that says what runs names Linux x86-64 (D1460).

Spork is an independent project. It is not made or endorsed by NVIDIA or by any laptop
maker. Product names belong to their owners. Never use another company's logo, colour or
typeface as if it were ours.

## 1. Character

A line cook who is also a careful engineer: calm, dry, exact, and generous with what they
know. Clear first, playful second. Keep the joke short.

| Spork is | Spork is not |
|---|---|
| Warm and plain | Cute, loud or chatty |
| Exact with numbers | Vague ("a lot of memory") |
| Wry in small doses | Joking while the user is stuck |
| An editorial page | A neon gamer panel or a purple-gradient AI dashboard |

## 2. Voice

1. **Say the literal thing first.** Use short sentences, active voice and present tense.
   Follow Google developer documentation style. Add a flourish only when it helps. Keep
   it short.
2. **Controls are literal verbs**: Load, Unload, Download, Install, Undo. A button never
   says "Fire it up".
3. **Numbers carry units and a reference**: "19.6 GB of 96 GB GPU memory". Every number
   has its own unit: "19.6 GB of 96 GB", never "19.6 of 96 GB". **A size** is in units of
   2^10 bytes with the labels MB and GB, as Windows shows it: 1 MB is 2^20 bytes and 1 GB
   is 2^30 bytes. A size then equals what Task Manager, Explorer and the firmware setup
   show. A size below 1 GB is in MB, as a whole number. A size in GB, and every other
   number, has one decimal at most. A number has a comma between thousands. An amount
   above zero that rounds to zero never shows as zero: it shows as "<1 MB", or as "<0.1"
   with its unit. A reading that is missing or cannot be right shows as "No reading yet",
   never as a number.
4. **An error says what happened, why, and what to do next.** No "Oops". No blame.
5. **No exclamation marks. No emoji.**
6. **Kitchen words live in**: page straplines, the group headings of the rail, the line
   and the label of the pass, the headings of the sections of Home, the grade card, empty
   states, status lines, success notices. **They never appear in**: errors, confirmations
   before something is removed or changed, settings labels, CLI output meant for scripts.
   The two themes keep their names among the settings: Linen and Cast iron. Plain speech
   calls them Light and Dark.
7. **Plain speech** is a setting. It replaces every flavoured string with the literal
   one. Every flavoured string therefore has a literal twin in the string table.

### Vocabulary

The table lists every flavoured string that ships, with its literal twin, and the terms
that the pages to come will use. A test compares it with the string table
(`web/src/strings/table.ts`). `{date}` stands for a date.

| Literal | Flavoured | Where the flavour may show |
|---|---|---|
| Loaded models | Now serving | Home section, the label of the pass |
| Nothing is loaded | The kitchen is closed | The line of the pass when it is empty |
| Model is ready | Order up | Success notice |
| Unloaded when idle | 86'd after 15 minutes idle | Status line |
| This machine, at a glance | The kitchen, at a glance | Home strapline |
| Memory | The plate | Home section |
| Request log | Tickets | Usage section |
| Talk to a loaded model | Table talk | Chat strapline |
| Models on this machine | The pantry | Models strapline |
| Catalog | The menu | Discover strapline |
| Downloads | Deliveries | Discover section |
| Inference engines on this machine | The stoves | Engines strapline |
| Checks of this machine | Health inspection | Doctor strapline |
| Doctor | Health inspection | Title of the grade card |
| Doctor has not run yet | Not inspected yet | Grade card without a grade |
| Checked {date} | Inspected {date} | Date of the grade card |
| Benchmark | Taste test | Bench strapline |
| Usage history | The receipts | Usage strapline |
| Coding agents and chat clients | Front of house | Integrations strapline |
| Folders, network, updates and appearance | House rules | Settings strapline |
| Every token and component | Mise en place | Gallery strapline |
| Not built yet | Not on the menu yet | A page that is not built yet |
| Sign-in needed | Staff only | Strapline of the page for a browser without a session |
| Used, or too old | Already picked up | Strapline of the page for a sign-in link that did not work |
| No answer at this address | The kitchen is dark | Strapline of the page for a daemon that does not answer |
| Serving | Service | Group heading of the rail |
| Models and engines | Provisions | Group heading of the rail |
| Reports | Measures | Group heading of the rail |
| Setup | House | Group heading of the rail |
| Light | Linen | Name of the light theme |
| Dark | Cast iron | Name of the dark theme |
| Launch settings | Recipe | Everywhere (this one is also the literal term) |
| Conversion | Prep | Everywhere (also the literal term) |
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

#### Exact values

The values live in `web/src/ui/tokens.css`. Each colour is one declaration with two
values, `light-dark(Linen, Cast iron)`. The theme follows the system. The user can fix it
to Linen or to Cast iron. A test reads that file, converts every colour to sRGB, and
measures every pair that the components use together. The pairs are listed in
`web/src/ui/contrast.ts`. Change a value in the token file first, then in this table.

The tokens use `oklch()` and `light-dark()`, and the style sheets use `:has()`. The
workbench therefore needs Chrome 123, Edge 123, Firefox 121 or Safari 17.5, or a later
version: these are the first that have all three. The build keeps the three as written
(`cssTarget` in `web/vite.config.ts`). An older browser cannot read the colour tokens.

| Token | Linen | Cast iron |
|---|---|---|
| `--paper` | `oklch(0.963 0.008 88)` | `oklch(0.155 0.006 70)` |
| `--surface` | `oklch(0.991 0.004 88)` | `oklch(0.205 0.007 70)` |
| `--ink` | `oklch(0.235 0.012 60)` | `oklch(0.925 0.012 85)` |
| `--ink-2` | `oklch(0.44 0.018 65)` | `oklch(0.73 0.018 80)` |
| `--rule` | `oklch(0.865 0.01 80)` | `oklch(0.3 0.008 70)` |
| `--copper` | `oklch(0.53 0.125 48)` | `oklch(0.74 0.115 55)` |
| `--basil` | `oklch(0.47 0.105 150)` | `oklch(0.77 0.12 150)` |
| `--saffron` | `oklch(0.58 0.12 72)` | `oklch(0.82 0.125 85)` |
| `--beet` | `oklch(0.46 0.155 10)` | `oklch(0.72 0.13 10)` |
| `--slate` | `oklch(0.46 0.065 250)` | `oklch(0.77 0.065 250)` |

The components need more colours than the ten above. Each one is derived from them.

| Token | Linen | Cast iron | Use |
|---|---|---|---|
| `--pass` | `oklch(0.925 0.007 240)` | `oklch(0.115 0.004 240)` | The steel band of the pass |
| `--ink-3` | `oklch(0.62 0.014 70)` | `oklch(0.52 0.012 75)` | Disabled text and marks |
| `--rule-strong` | `oklch(0.57 0.014 70)` | `oklch(0.6 0.012 70)` | The edge of a control |
| `--rule-heavy` | `oklch(0.235 0.012 60)` | `oklch(0.62 0.014 80)` | The rules that structure a page, the chosen tab |
| `--focus` | `oklch(0.5 0.13 255)` | `oklch(0.75 0.11 255)` | The focus ring |
| `--hatch` | `oklch(0.44 0.018 65)` | `oklch(0.73 0.018 80)` | The lines of the hatched, crossed and dotted fills |
| `--primary` | `oklch(0.235 0.012 60)` | `oklch(0.87 0.014 85)` | The primary button, a control that is on |
| `--primary-hover` | `oklch(0.34 0.014 60)` | `oklch(0.925 0.012 85)` | The primary button under the pointer |
| `--on-primary` | `oklch(0.991 0.004 88)` | `oklch(0.155 0.006 70)` | Text and marks on the primary fill |
| `--basil-wash` | `oklch(0.945 0.03 150)` | `oklch(0.24 0.03 150)` | The ground of a notice or a badge: good |
| `--saffron-wash` | `oklch(0.95 0.045 85)` | `oklch(0.25 0.035 85)` | The ground of a notice or a badge: caution |
| `--beet-wash` | `oklch(0.945 0.025 10)` | `oklch(0.24 0.035 10)` | The ground of a notice or a badge: failure |
| `--slate-wash` | `oklch(0.945 0.018 250)` | `oklch(0.24 0.025 250)` | The ground of a notice or a badge: information |
| `--hover` | `--ink` at 6 % | `--ink` at 8 % | Laid over any ground under the pointer |
| `--press` | `--ink` at 11 % | `--ink` at 14 % | Laid over any ground while pressed, or chosen |
| `--scrim` | `--ink` at 42 % | black at 62 % | Behind a dialog |
| `--shadow-color` | `--ink` at 16 % | black at 50 % | The shadow of a raised surface |

What follows from the values:

- **The primary button is ink, not copper.** A view has one primary button, and copper
  stays for the spark, the pilot light and the one emphasis of a view.
- **Saffron marks an icon or an edge, never text.** In Linen it reaches 3:1 on every
  ground, not 4.5:1.
- **A status is an icon with its own outline, and a word in ink.** The colour is on the
  icon only.
- **Texture comes from print.** Reserved memory is hatched, locked memory is
  cross-hatched, and memory that another program holds is dotted. All three use
  `--hatch`. No second colour is needed.

### 3.2 Type

| Role | Face | Notes |
|---|---|---|
| Display | Fraunces (variable) | Page titles, the inspection grade, large numbers. Lining numerals. Used sparingly. |
| Text and UI | Atkinson Hyperlegible Next | Everything people read and click. Clear 0/O and 1/l/I. |
| Data and code | Atkinson Hyperlegible Mono | Numbers in tables, IDs, command lines, logs. Tabular numerals. |

All three are open-licensed and ship inside the app. No font is loaded from the network.

#### Packages

The faces come from Fontsource packages on npm. All three are under the SIL Open Font
License 1.1. The build takes the Latin subset only, as variable WOFF2 files.

| Face | Package | File | Bytes |
|---|---|---|---|
| Fraunces, upright: weight and optical size | `@fontsource-variable/fraunces` 5.3.2 | `fraunces-latin-opsz-normal.woff2` | 67,380 |
| Fraunces, italic: weight | `@fontsource-variable/fraunces` 5.3.2 | `fraunces-latin-wght-italic.woff2` | 45,552 |
| Atkinson Hyperlegible Next, upright: weight | `@fontsource-variable/atkinson-hyperlegible-next` 5.3.1 | `atkinson-hyperlegible-next-latin-wght-normal.woff2` | 33,996 |
| Atkinson Hyperlegible Mono, upright: weight | `@fontsource-variable/atkinson-hyperlegible-mono` 5.3.1 | `atkinson-hyperlegible-mono-latin-wght-normal.woff2` | 17,752 |

The four files add 164,680 bytes to the build. The Atkinson faces ship upright only. A
page that needs a true italic in running text adds the italic file of Atkinson
Hyperlegible Next (37,644 bytes).

#### Scale

Sizes are in rem, so they follow the font size and the zoom of the browser. One rem is
16 pixels by default.

| Token | Face | Weight | Size / line | Use |
|---|---|---|---|---|
| `--type-grade` | Fraunces | 600 | 6rem / 1 | The letter of the grade card |
| `--type-title` | Fraunces | 560 | 2.75rem / 1.1 | The page title |
| `--type-number` | Fraunces | 500 | 1.75rem / 1.15 | One large figure, with its unit beside it |
| `--type-strapline` | Fraunces italic | 400 | 1.25rem / 1.75rem | The line beside the page title |
| `--type-aside` | Fraunces italic | 400 | 0.9375rem / 1.375rem | A flavoured word in a small place |
| `--type-heading` | Atkinson Hyperlegible Next | 650 | 1.125rem / 1.5rem | The heading of a section |
| `--type-lead` | Atkinson Hyperlegible Next | 400 | 1.125rem / 1.625rem | One opening sentence |
| `--type-subheading` | Atkinson Hyperlegible Next | 650 | 0.9375rem / 1.375rem | The heading of a card, a notice or a bar |
| `--type-label` | Atkinson Hyperlegible Next | 520 | 0.9375rem / 1.375rem | Buttons and tabs |
| `--type-body` | Atkinson Hyperlegible Next | 400 | 0.9375rem / 1.375rem | Sentences |
| `--type-small` | Atkinson Hyperlegible Next | 400 | 0.8125rem / 1.125rem | Hints, captions and table cells |
| `--type-micro` | Atkinson Hyperlegible Next | 520 | 0.75rem / 1rem | Badges and column heads |
| `--type-data` | Atkinson Hyperlegible Mono | 400 | 0.8125rem / 1.125rem | Numbers, paths and IDs |

**Fraunces speaks.** It sets the page title, the grade letter and a large figure. Its
italic sets a flavoured line that stands apart from the working text: the strapline, the
heading of a group in the rail, the line and the label of the pass, the title of the
grade card, and a flavoured title of an empty state. Rule 6 of section 2 says where a
flavoured line may show. This paragraph says only which face sets it. **Atkinson
Hyperlegible Next works**: every label, control, section heading and sentence.
**Atkinson Hyperlegible Mono counts**: numbers, paths and IDs.

In a window narrower than 40rem the page title is `2.25rem` (`--text-title-narrow`), so a
long title still fits. A 1280-pixel window at 200 percent zoom is that narrow.

### 3.3 Shape and signature elements

- **The ticket.** A loaded model and a request are tickets: a card with a perforated top
  edge, a monospaced number, and a short status. Tickets hang on **the pass**, the strip
  at the top of the window that shows what is being served on every page. Only real
  orders are tickets. Do not use the shape for decoration. A ticket that loads shows its
  progress under the status: a thin bar and the percentage. When the engine reports no
  value, the bar is empty and dashed, and the ticket shows no number.
- **The plate.** Memory is a plate: one bar per limit (GPU share, Windows RAM), divided
  into what each thing uses, with hatching for memory that is reserved or locked. It reads
  like a ruler, with numbers at the ends. A list under the bar says the same in words. It
  names the kind of each fill, because two hatchings are hard to tell apart: reserved,
  locked, held by another program. An amount without a reading says so in its row, and
  the sum then says that it is the least the true sum can be.
- **The grade card.** The Doctor result is a framed card with a large serif letter and the
  date, like a restaurant inspection notice.
- **The pilot light.** A small copper mark that moves only while tokens are generated.
- Corners are slightly rounded (4 to 6 px). Lines are one pixel. Shadows are short and
  rare. Charts are drawn like print: ink lines, hatched fills, no gradient areas.

#### Exact values

| Token | Value | Use |
|---|---|---|
| `--radius-control` | 4px | Controls, badges, notices, tickets |
| `--radius-card` | 6px | Cards and dialogs |
| `--radius-round` | 999px | The track of a switch |
| `--line` | 1px | Every rule and every edge |
| `--line-strong` | 2px | The focus ring, the mark under a chosen tab or segment |
| `--line-heavy` | 3px | The rule under the pass |
| `--space-1` to `--space-9` | 0.25, 0.5, 0.75, 1, 1.5, 2, 3, 4, 6rem | Space, on a 4-pixel base |
| `--rail-width` | 14rem | The navigation rail |
| `--pass-height` | 4rem | The pass |
| `--content-max` | 70rem | The widest page content |
| `--measure` | 68ch | The longest line of running text |

Lines are one pixel, with three exceptions that carry meaning: the focus ring and the
mark of a chosen tab or segment are two pixels, and the rule under the pass is three. A
dialog is the only thing with a shadow.

### 3.4 Icons

One stroke weight, round caps, a 20-pixel grid, drawn for Spork. Control icons are plain
(load, stop, copy, download). Brand icons are few: the spork, the plate, the ticket, the
flame.

The stroke is `1.5` pixels on screen. An icon that is drawn smaller than the grid keeps
that stroke: at 16 pixels the stroke is 1.875 units of the grid. An icon that is drawn
larger scales its stroke with the drawing. The spinner and the outline of the pilot light
at rest follow the same rule. No part of an icon has a stroke of its own. A dot is a ring
of radius 0.4 that the stroke closes, so it is wider than a line and shows at 16 pixels.

### 3.5 Motion

Short and functional: 120 to 200 ms, ease-out. Motion shows cause and effect (a ticket
arrives on the pass) and live work (the pilot light). Everything respects the system's
reduced-motion setting. Nothing loops for decoration.

| Token | Value |
|---|---|
| `--duration-fast` | 120ms |
| `--duration` | 160ms |
| `--duration-slow` | 200ms |
| `--ease-out` | `cubic-bezier(0.22, 1, 0.36, 1)` |
| `--ease-in-out` | `cubic-bezier(0.65, 0, 0.35, 1)` |

Two things loop, and only while work runs: the spinner (one turn in 800ms) and the lit
pilot light (one flicker in 1100ms). The spinner marks a busy control, and a ticket that
loads without a value. With reduced motion every duration is 0ms, the lit pilot light
stands still, and the spinner fades in place.

## 4. The mark

A spork seen from above, tilted 20 degrees: a round bowl that ends in three short tines,
on a plain handle. A four-point spark sits off the tip of one tine. It works in one
colour at 16 pixels. The spark may be copper; the rest is ink.

The mark has two drawings, in `web/src/ui/Mark.tsx`. The large drawing is on a 48-pixel
grid. The small drawing is on a 16-pixel grid, with a wider bowl, wider notches and a
larger spark. It is used up to 24 pixels, and it is the favicon
(`web/public/favicon.svg`).

## 5. Check before you ship a screen

- Could this screen belong to any other local inference tool? If yes, it is not finished.
- Is there more than one copper element competing for attention?
- Does every flavoured string have a literal twin, and does plain speech show it?
- Does it read correctly with no colour (greyscale) and with a screen reader?
- Is every number given a unit and a reference?
- Does it hold up at 1280 by 720 and at 200 percent zoom?

## 6. The site

The site at rtxspork.com uses the tokens, the faces and the element defaults of the
workbench. Its source is in `site/`. These rules add to sections 1 to 5, for the site only.

- **The copy is for developers.** The page shows commands, numbers, tables and short
  lists. A section has no sentence that restates its heading. A feature point is a
  fragment of a few words, with no clause of condition ("unless", "when", "if", "after"):
  the conditions are in the guide. A remark about a command is a comment in its block. A
  speed stands with a link to its conditions. The spelling is American, as in the README.
  The rules for the words of the site are in [prose.md](prose.md).
- **One display line.** The display line of a page is Fraunces at `--site-display`. Every
  other heading is the text face, as in the workbench: a section at `--site-heading`, a
  part of a section at `--site-subheading`. Running text is `--site-text`, and a button
  is `--site-button` high. These sizes live in `site/src/site.css`.
- **A flavoured line stands beside its literal twin.** The site has no plain-speech
  setting, so a flavoured line shows only next to a literal line that says the same thing.
  The home page has none. The page for a missing address has one: "Not on the menu." above
  "This page does not exist." No flavour in the requirements, the install part, a caption
  or the footer.
- **Copper is the spark of the masthead and the bar of a Basalt row.** In the benchmark
  table the engine name of such a row is also strong, so the colour never stands alone.
  The mark in the footer is ink only. The primary button is ink, as in the workbench.
- **The site follows the system theme.** It runs no script, so it has no theme switch.
  Every screenshot exists in Linen and in Cast iron, and the page picks one with
  `prefers-color-scheme`.
- **Screenshots come from the fake daemon.** `tools/site-shots` renders the workbench
  against the fake daemon of the tests, with invented names and numbers. The only real
  names are public product names. The page says next to the screenshots that the values are
  invented.
- **Nothing comes from another server.** No script, no cookie, no analytics, and no font,
  image or style sheet from another server. A link to another site is fine.
  `site/check.mjs` checks this.
