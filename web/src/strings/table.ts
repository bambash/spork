// The string table. Every string a user can read comes from here.
//
// An entry is a literal string, or a flavoured string with its literal twin
// (docs/brand.md section 2). Plain speech shows the twin. Rules that the tests
// enforce:
//
//   - A flavoured entry has a twin that says the same thing in plain words.
//   - Keys under `nav.`, `action.` and `prefs.` label controls. They are
//     literal, except the names of the two themes.
//   - Errors, confirmations and settings never carry kitchen words.
//   - No exclamation marks.
//
// `{name}` marks a value that the caller fills in.

/** A flavoured string and its literal twin. */
export interface Flavoured {
  readonly flavoured: string;
  readonly literal: string;
}

/** One entry of the string table. */
export type Entry = string | Flavoured;

/** Every string of the workbench, by key. A flavoured entry holds its literal twin. */
export const table = {
  // The product.
  "app.name": "Spork",

  // The shell.
  "shell.skip": "Skip to the page content",
  "shell.home": "Spork: go to Home",
  "shell.documentTitle": "{page} · Spork",
  "rail.label": "Main",
  "rail.open": "Navigation",
  "rail.group.service": { flavoured: "Service", literal: "Serving" },
  "rail.group.provisions": { flavoured: "Provisions", literal: "Models and engines" },
  "rail.group.measures": { flavoured: "Measures", literal: "Reports" },
  "rail.group.house": { flavoured: "House", literal: "Setup" },

  // Navigation labels. They are also the page titles.
  "nav.home": "Home",
  "nav.serve": "Serve",
  "nav.chat": "Chat",
  "nav.models": "Models",
  "nav.discover": "Discover",
  "nav.engines": "Engines",
  "nav.doctor": "Doctor",
  "nav.bench": "Bench",
  "nav.usage": "Usage",
  "nav.integrations": "Integrations",
  "nav.settings": "Settings",
  "nav.gallery": "Gallery",

  // The pass.
  "pass.label": { flavoured: "Now serving", literal: "Loaded models" },
  "pass.empty": { flavoured: "The kitchen is closed", literal: "Nothing is loaded" },

  // Preferences.
  "prefs.label": "Appearance",
  "prefs.theme": "Theme",
  "prefs.theme.system": "System",
  "prefs.theme.linen": { flavoured: "Linen", literal: "Light" },
  "prefs.theme.castIron": { flavoured: "Cast iron", literal: "Dark" },
  "prefs.plainSpeech": "Plain speech",

  // Page straplines.
  "page.home.strapline": {
    flavoured: "The kitchen, at a glance",
    literal: "This machine, at a glance",
  },
  "page.serve.strapline": {
    flavoured: "The line",
    literal: "Loaded models, recipes and the gateway",
  },
  "page.chat.strapline": { flavoured: "Table talk", literal: "Talk to a loaded model" },
  "page.models.strapline": { flavoured: "The pantry", literal: "Models on this machine" },
  "page.discover.strapline": { flavoured: "The menu", literal: "Catalog" },
  "page.engines.strapline": {
    flavoured: "The stoves",
    literal: "Inference engines on this machine",
  },
  "page.doctor.strapline": { flavoured: "Health inspection", literal: "Checks of this machine" },
  "page.bench.strapline": { flavoured: "Taste test", literal: "Benchmark" },
  "page.usage.strapline": { flavoured: "The receipts", literal: "Usage history" },
  "page.integrations.strapline": {
    flavoured: "Front of house",
    literal: "Coding agents and chat clients",
  },
  "page.settings.strapline": {
    flavoured: "House rules",
    literal: "Folders, network, updates and appearance",
  },
  "page.gallery.strapline": {
    flavoured: "Mise en place",
    literal: "Every token and component",
  },

  // What each page will hold. The "not built yet" page shows it.
  "page.home.summary":
    "What is being served now, machine vitals, memory, the Doctor grade, and what needs attention.",
  "page.serve.summary":
    "Loaded models, recipes, the effective command line, logs, the gateway and its keys.",
  "page.chat.summary": "A conversation with a loaded model, with reasoning and images.",
  "page.models.summary": "The library of models: families, variants, details and launch.",
  "page.discover.summary": "The catalog, Hugging Face search and downloads.",
  "page.engines.summary": "Engine installs, versions, updates and rollback.",
  "page.doctor.summary":
    "Checks of the machine: findings, plain explanations, and fixes that can be undone.",
  "page.bench.summary": "Benchmarks, their history and comparisons.",
  "page.usage.summary": "Usage history from the request log.",
  "page.integrations.summary":
    "Setup for coding agents and chat clients, with a backup, a diff, an undo and a connection test.",
  "page.settings.summary": "Folders, network, updates, power policy and appearance.",
  "page.gallery.summary": "Every token, the type scale, the icons, and every component in every state.",

  // The shared page for a route that has no page yet.
  "notbuilt.headline": { flavoured: "Not on the menu yet", literal: "Not built yet" },
  "notbuilt.body": "This page is not built yet. It will hold:",

  // An address that matches no route.
  "notfound.title": "Page not found",
  "notfound.strapline": "No page has this address",
  "notfound.body": "Check the address, or pick a page from the navigation.",

  // A page that fails while it shows.
  "pagefail.title": "This page stopped working",
  "pagefail.body": "The rest of the workbench still works. Reload to try again.",
  "pagefail.detail": "The error was:",

  // The whole workbench fails. The page that says so stands alone.
  "appfail.title": "Spork stopped working",
  "appfail.body": "The workbench cannot show this window. Reload to try again.",

  // Home.
  "home.serving.title": { flavoured: "Now serving", literal: "Loaded models" },
  "home.serving.empty": "Nothing is loaded.",
  "home.serving.hint": "A loaded model appears here with its status and its memory.",
  "home.plate.title": { flavoured: "The plate", literal: "Memory" },
  "home.plate.gpu": "GPU memory share",
  "home.plate.ram": "Windows RAM",
  "home.plate.hint":
    "One bar for each limit. Hatching marks memory that is reserved or locked.",
  "home.grade.hint": "Doctor checks the machine and gives a grade from A to C.",
  "home.vitals.title": "Vitals",
  "home.vitals.empty": "No readings yet.",
  "home.vitals.hint": "Live readings of the machine appear here.",
  "home.attention.title": "Needs attention",
  "home.attention.empty": "Nothing to show yet.",
  "home.attention.hint": "Findings and failures that need a decision appear here.",

  // Actions. A control says what it does, as a literal verb.
  "action.backHome": "Back to Home",
  "action.openModels": "Open Models",
  "action.openDoctor": "Open Doctor",
  "action.close": "Close",
  "action.dismiss": "Dismiss",
  "action.reload": "Reload",

  // Components.
  "button.busy": "Working",
  "link.external": "External link",
  "notice.success": "Success",
  "notice.caution": "Caution",
  "notice.failure": "Failure",
  "notice.info": "Information",
  "field.error": "Error",
  "pilot.active": "Generating",
  "pilot.idle": "Not generating",
  "grade.title": { flavoured: "Health inspection", literal: "Doctor" },
  "grade.letter": "Grade {grade}",
  "grade.none": { flavoured: "Not inspected yet", literal: "Doctor has not run yet" },
  "grade.date": { flavoured: "Inspected {date}", literal: "Checked {date}" },
  "plate.used": "{used} of {limit} used",
  "plate.usedPartial": "At least {used} of {limit} used",
  "plate.free": "Free",
  "plate.freeAtMost": "Free, at most",
  "plate.over": "{amount} over the limit",
  "plate.overAtLeast": "At least {amount} over the limit",
  // A row of the legend whose fill has a meaning: the name, then the kind.
  "plate.entry": "{name}, {kind}",
  "plate.fill.reserved": "reserved",
  "plate.fill.locked": "locked",
  "plate.fill.other": "held by another program",
  "meter.value": "{value} of {max}",
  "reading.none": "No reading yet",
  "ticket.number": "No. {number}",
  "ticket.progress": "Loading",

  // A number with its unit. The space does not break, so a unit never stands
  // alone at the start of a line. Sizes are in units of 2^10 bytes
  // (docs/brand.md section 2, rule 3).
  "amount.unit": "{amount}\u00a0{unit}",
  "unit.mb": "MB",
  "unit.gb": "GB",
} as const satisfies Record<string, Entry>;

/** A key of the string table. */
export type StringKey = keyof typeof table;
