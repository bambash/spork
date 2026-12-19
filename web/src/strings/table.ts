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
    "One bar for each limit: the GPU memory share and Windows RAM. Commit charge is the memory that Windows has promised, against the most it can promise.",
  "home.grade.hint": "Doctor checks the machine and gives a grade from A to C.",
  "home.vitals.title": "Vitals",
  "home.vitals.empty": "No readings yet.",
  "home.vitals.hint": "Live readings of the machine appear here.",
  "home.attention.title": "Needs attention",
  "home.attention.empty": "Nothing to show yet.",
  "home.attention.hint": "Findings and failures that need a decision appear here.",

  // Home: the memory in use and the vitals of the machine.
  "home.plate.inUse": "In use",
  "home.plate.commit": "Commit charge",
  "home.vitals.gpuUse": "GPU use",
  "home.vitals.gpuTemp": "GPU temperature",
  "home.vitals.gpuPower": "GPU power",
  "home.vitals.cpuUse": "CPU use",
  "home.vitals.diskHome": "Disk of the home folder",
  "home.vitals.diskModels": "Disk of the models folder",
  "home.vitals.diskFree": "{free} free of {total}",
  "home.vitals.power": "Power source",
  "home.vitals.powerAc": "Plugged in",
  "home.vitals.powerBattery": "On battery",
  "home.vitals.powerBatteryCharge": "On battery, {percent} charged",
  "home.vitals.range": "Last ten minutes: {low} to {high}",
  "home.vitals.noHistory": "No reading in the last ten minutes",
  "unit.celsius": "°C",
  "unit.watts": "W",

  // Home: what this daemon is, from its meta route.
  "home.about.title": "About this Spork",
  "home.about.version": "Version",
  "home.about.controlPort": "Workbench and API port",
  "home.about.gatewayPort": "Gateway port",
  "home.about.home": "Home folder",
  "home.about.live": "Live updates",
  "home.about.failed": "The details of this Spork could not be read.",

  // The state of an instance.
  "instance.state.queued": "Queued",
  "instance.state.starting": "Starting",
  "instance.state.loading": "Loading",
  "instance.state.ready": "Ready",
  "instance.state.stopping": "Unloading",
  "instance.state.stopped": "Unloaded",
  "instance.state.failed": "Failed",
  "instance.state.unknown": "Unknown state",
  "instance.detail": "{engine} · {name}",
  "instance.loadTime": "Loaded in {time}",

  // Serve.
  "serve.instance.title": "Running model",
  "serve.instance.empty": "Nothing is loaded.",
  "serve.instance.hint": "Load a model from the list below. It shows here with its state and its load progress.",
  "serve.fleet.reading": "Reading the running model",
  "serve.fleet.failed": "The running model could not be read.",
  "serve.notAvailable.title": "Serving is not available",
  "serve.notAvailable.body":
    "This Spork runs without the service that loads and serves models. Start Spork again. If this stays, the daemon log says why the service did not start.",
  "serve.notAvailable.short": "No models can be served while the service is not available.",
  "serve.models.title": "Models to serve",
  "serve.models.caption": "Models that this Spork can serve",
  "serve.models.reading": "Reading the list of models",
  "serve.models.failed": "The list of models could not be read.",
  "serve.models.empty": "No model can be served yet.",
  "serve.models.emptyHint": "A model shows here once it is on this machine and an engine can serve it.",
  "serve.col.name": "Model",
  "serve.col.engine": "Engine",
  "serve.col.format": "Format",
  "serve.col.size": "Size",
  "serve.col.context": "Context",
  "serve.col.action": "Action",
  "serve.context.tokens": "{amount} tokens",
  "serve.demo": "Demo",
  "serve.loadModel": "Load {model}",
  "serve.oneAtATime": "Spork serves one model at a time. Unload the running model to load another.",
  "serve.busy.title": "Another model is running.",
  "serve.ready.title": { flavoured: "Order up", literal: "Model is ready" },
  "serve.ready.body": "It answers on the Chat page and through the gateway.",
  "serve.failed.load": "The model did not load.",
  "serve.failed.exited": "The engine stopped by itself.",
  "serve.stopFailed.title": "The unload is not confirmed.",
  "serve.endedAway.title": "The model is not running.",
  "serve.unloadFailed.title": "The model did not unload.",
  "serve.log.title": "Engine log",
  "serve.log.reading": "Reading the engine log",
  "serve.log.failed": "The engine log could not be read.",
  "serve.log.empty": "The engine has written nothing to its log.",
  "serve.settings.open": "Load with settings",
  "serve.settings.openModel": "Load {model} with settings",
  "serve.settings.title": "Launch settings for {model}",
  "serve.settings.reading": "Reading the launch settings",
  "serve.settings.failed": "The launch settings could not be read.",
  "serve.settings.loadFailed": "The model did not load with these settings.",
  "serve.settings.simple": "Common settings",
  "serve.settings.advanced": "Advanced settings",
  "serve.settings.default": "Default: {value}.",
  "serve.settings.defaultNone": "Default: the engine decides.",
  "serve.settings.engineDecides": "Engine default",
  "serve.settings.range": "From {min} to {max}.",
  "serve.settings.atLeast": "At least {min}.",
  "serve.settings.atMost": "At most {max}.",
  "serve.settings.on": "On",
  "serve.settings.off": "Off",
  "serve.settings.modelContext": "The model states a context of {context}.",
  "serve.settings.notANumber": "Enter a number, or leave the field empty for the default.",
  "serve.settings.cancel": "Cancel",
  "serve.launch.title": "Launch settings",
  "serve.launch.defaults": "The engine runs with its default settings.",
  "serve.launch.command": "Command line",
  "serve.launch.commandLabel": "The command that started the engine",

  // Chat.
  "chat.checking": "Checking for a ready model",
  "chat.fleetFailed": "The state of the loaded models could not be read.",
  "chat.none.title": "No model is ready.",
  "chat.none.hint": "Load a model on Serve. When it is ready, you can talk to it here.",
  "chat.loading.title": "The model is still loading.",
  "chat.loading.hint": "The conversation can start when the model is ready. Serve shows the progress.",
  "chat.partner": "Talking to {model}",
  "chat.empty.title": "No messages yet.",
  "chat.empty.hint": "Write a message below. The reply shows as the model writes it.",
  "chat.log.label": "Conversation",
  "chat.you": "You",
  "chat.input.label": "Message",
  "chat.input.hint": "Enter sends the message. Shift+Enter starts a new line. Escape stops a reply.",
  "chat.waiting": "Waiting for the reply",
  "chat.speed": "{speed} for this reply, measured from its first token",
  "chat.length": "The reply reached its length limit.",
  "chat.stopped": "Stopped. The text above is what the model wrote before the stop.",
  "chat.cut.title": "The reply was cut off.",
  "chat.cut.body":
    "The connection ended before the reply was complete. The text above is what arrived. Send the message again to retry.",
  "chat.failed.title": "The model did not reply.",
  "chat.thinking.live": "Thinking",
  "chat.thinking.done": "Thinking before the reply",
  "chat.unanswered": "Not answered. This message is left out of what the model sees next.",
  "chat.reply.table": "Table from the reply",
  "action.sendAgain": "Send again",
  "action.copyCode": "Copy code",

  // The Settings page: the gateway.
  "settings.gateway.title": "Gateway",
  "settings.gateway.intro":
    "Programs that speak the OpenAI or Anthropic API reach the loaded model through the gateway. Choose the address and the port where it listens.",
  "settings.gateway.reading": "Reading the gateway settings",
  "settings.gateway.readFailed": "The gateway settings could not be read.",
  "settings.gateway.notAvailable.title": "Gateway settings are not available",
  "settings.gateway.notAvailable.body":
    "This Spork runs without the gateway, so its address cannot be changed here.",
  "settings.gateway.address": "Address",
  "settings.gateway.address.local": "This machine only",
  "settings.gateway.address.all": "Every address",
  "settings.gateway.address.one": "One address",
  "settings.gateway.address.hintLocal": "127.0.0.1. Only programs on this machine can connect.",
  "settings.gateway.address.hintAll": "0.0.0.0. Every network address of this machine.",
  "settings.gateway.ip": "IP address",
  "settings.gateway.ip.hint":
    "An IPv4 or IPv6 address of this machine. Clients use the IP address: a host name does not work here.",
  "settings.gateway.ip.empty": "Type an IP address of this machine.",
  "settings.gateway.port": "Port",
  "settings.gateway.port.hint": "A whole number from 1 to 65535.",
  "settings.gateway.port.notNumber": "The port must be a whole number from 1 to 65535.",
  "settings.gateway.lan.title": "Other machines can use the loaded model",
  "settings.gateway.lan.body":
    "With this address, every machine that reaches this one on the network can send requests to the loaded model with an API key. Clients use the IP address, not the name of this machine. Windows may ask whether Spork may use the network.",
  "settings.gateway.saved": "Saved. The gateway listens on the new address.",
  "settings.gateway.saveFailed": "The gateway settings were not saved.",
  "settings.gateway.bound": "The gateway listens on {address}.",
  "settings.gateway.clientUrl": "Base URL for clients",
  "settings.gateway.notListening": "The gateway listens on no address now. Save an address to bind it again.",
  "settings.gateway.lan.noKey.title": "Create an API key first",
  "settings.gateway.lan.noKey.body":
    "An address that other machines can reach needs at least one API key, so Spork refuses to save it until a key exists. Create a key under API keys below.",
  "settings.gateway.fallback.title": "The gateway listens on this machine only",
  "settings.gateway.fallback.body":
    "The saved address is {host}, but no API key existed when Spork started, so the gateway listens on 127.0.0.1. Create a key, then save the address again.",

  // The Settings page: the API keys of the gateway.
  "settings.keys.title": "API keys",
  "settings.keys.intro":
    "A program that calls the gateway sends a key as Authorization: Bearer, or as x-api-key. Once a key exists, every request needs one.",
  "settings.keys.reading": "Reading the API keys",
  "settings.keys.readFailed": "The API keys could not be read.",
  "settings.keys.notAvailable.title": "API keys are not available",
  "settings.keys.notAvailable.body": "This Spork runs without API keys for the gateway.",
  "settings.keys.empty": "No key yet. Programs on this machine can use the gateway without a key.",
  "settings.keys.caption": "API keys of the gateway",
  "settings.keys.column.name": "Name",
  "settings.keys.column.scope": "Scope",
  "settings.keys.column.created": "Created",
  "settings.keys.column.lastUsed": "Last used",
  "settings.keys.column.actions": "Actions",
  "settings.keys.never": "Never",
  "settings.keys.name": "Name",
  "settings.keys.name.hint": "Say where the key is used, such as the name of a program or a machine.",
  "settings.keys.name.empty": "Type a name for the key.",
  "settings.keys.scope": "Scope",
  "settings.keys.scope.inference": "Inference",
  "settings.keys.scope.inferenceModels": "Inference and models",
  "settings.keys.scope.hint":
    "Inference sends requests to a loaded model. Inference and models also lists the models and loads one on demand.",
  "settings.keys.create": "Create key",
  "settings.keys.createFailed": "The key was not created.",
  "settings.keys.created.title": "Key {name} created",
  "settings.keys.created.value": "The new API key",
  "settings.keys.created.once": "Copy the key now. Spork does not show it again: it keeps only a hash of it.",
  "settings.keys.revoke": "Revoke",
  "settings.keys.revokeNamed": "Revoke {name}",
  "settings.keys.revoke.title": "Revoke {name}?",
  "settings.keys.revoke.body": "Requests with this key are refused at once. A program that uses it needs a new key.",
  "settings.keys.revoke.keep": "Keep",
  "settings.keys.revokeFailed": "The key was not revoked.",

  // The Models page.
  "models.list.title": "Library",
  "models.list.caption": "Models that Spork found on this machine",
  "models.reading": "Reading the list of models",
  "models.failed": "The list of models could not be read.",
  "models.empty": "No model is on this machine yet.",
  "models.emptyHint":
    "Spork lists the GGUF files, Basalt packs and safetensors checkpoints in the model folders and in their subfolders, two levels deep. Add a folder below.",
  "models.search": "Search",
  "models.search.hint": "Matches the name, the ID and the location.",
  "models.filter.format": "Format",
  "models.filter.engine": "Engine",
  "models.filter.allFormats": "All formats",
  "models.filter.allEngines": "All engines",
  "models.count": "Showing {shown} of {total}",
  "models.noMatch": "No model matches.",
  "models.noMatchHint": "Change the search or the filters.",
  "models.col.name": "Model",
  "models.col.format": "Format",
  "models.col.engine": "Engine",
  "models.col.size": "Size",
  "models.col.context": "Context",
  "models.col.action": "Action",
  "models.path.none": "No files: a demo model",
  "models.loadStarted": "{model} is loading.",
  "models.loadStarted.body": "Serve shows its progress and the engine log.",
  "models.storage.title": "Storage",
  "models.storage.caption": "Models and their size on the disk, by format",
  "models.storage.count": "Models",
  "models.storage.total": "All formats",
  "models.folders.title": "Model folders",
  "models.folders.intro":
    "Spork reads models from these folders and from their subfolders, two levels deep. A change takes effect at once.",
  "models.folders.reading": "Reading the model folders",
  "models.folders.readFailed": "The model folders could not be read.",
  "models.folders.notAvailable.title": "Model folders are not available",
  "models.folders.notAvailable.body": "This Spork has no model library to change. In demo mode it shows pretend models.",
  "models.folders.main": "Main folder",
  "models.folders.main.hint": "The full path of the folder that Spork manages. Leave it empty for none.",
  "models.folders.extra": "Other folders",
  "models.folders.extra.none": "No other folder is set.",
  "models.folders.add": "Folder to add",
  "models.folders.add.hint": "The full path of a folder on this machine.",
  "models.folders.add.empty": "Type the full path of a folder.",
  "models.folders.removeFolder": "Remove {folder}",
  "models.folders.saved": "Saved. Spork reads the new folders now.",
  "models.folders.saveFailed": "The model folders were not saved.",

  // Requests.
  "request.unknownError": "The workbench met an error it does not know. Reload the page to try again.",

  // The Doctor page, and the findings of the doctor on Home. The grade card
  // keeps its own strings under `grade.`. Every string here is literal.
  "doctor.reading": "Reading the report of the doctor",
  "doctor.readFailed": "The report of the doctor could not be read.",
  "doctor.notAvailable.title": "Doctor is not available",
  "doctor.notAvailable.body": "This Spork runs without the doctor, so it cannot check this machine.",
  "doctor.runFailed": "The checks did not run again.",
  "doctor.empty": "The report holds no findings.",
  "doctor.counts": "Findings by status",
  "doctor.status.ok": "OK",
  "doctor.status.info": "Information",
  "doctor.status.warn": "Warning",
  "doctor.status.fail": "Failed",
  "doctor.status.unknown": "Unknown status",
  "doctor.finding.fieldNote": "Field notes: {note}",
  "doctor.fix.label": "Fix: {change}",
  "doctor.fix.admin": "Needs administrator rights.",
  "doctor.fix.noAdmin": "Needs no administrator rights.",
  "doctor.fix.isApplied": "This fix is applied. Undo puts the old value back.",
  "doctor.fix.previewLabel": "Preview of the fix",
  "doctor.fix.nothingYet": "Nothing has changed yet.",
  "doctor.fix.current": "Current value",
  "doctor.fix.proposed": "Proposed value",
  "doctor.fix.rights": "Administrator rights",
  "doctor.fix.rightsNeeded": "Needed",
  "doctor.fix.rightsNotNeeded": "Not needed",
  "doctor.fix.done": "The fix is applied.",
  "doctor.fix.doneBody": "The value was {previous}. It is now {value}.",
  "doctor.fix.undone": "The fix is undone.",
  "doctor.fix.undoneBody": "The value is {value} again.",
  "doctor.fix.expired": "The preview is no longer valid.",
  "doctor.fix.expiredBody": "A preview works once, and for five minutes. Preview the fix again.",
  "doctor.fix.previewFailed": "The fix could not be previewed.",
  "doctor.fix.applyFailed": "The fix was not applied.",
  "doctor.fix.undoFailed": "The fix was not undone.",
  "doctor.text.title": "Spork doctor report",
  "doctor.text.ran": "Ran at {time}",
  "doctor.text.grade": "Grade {grade}: {reason}",
  "doctor.text.finding": "[{status}] {title}: {summary}",
  "doctor.text.evidence": "{label}: {value}",
  "doctor.text.fixApplied": "Fix, applied: {change}",

  // The state of the event stream.
  "live.connecting": "Connecting",
  "live.open": "Connected",
  "live.down": "Reconnecting",
  "live.paused": "Live updates paused. Reconnecting to Spork.",

  // The shell with a session.
  "rail.version": "Spork {version}",
  "demo.title": "Demo mode",
  "demo.body": "The engine and the models are pretend. Nothing runs on the GPU.",

  // A command for the terminal, with its copy button.
  "command.copied": "Copied",
  "command.copyByHand": "Selected. Copy it with Ctrl+C.",
  "command.open": "spork open",
  "command.start": "spork start",

  // The pages without a session. Each says what happened, then the one
  // command that fixes it. They stand without the rail.
  "gate.checking": "Checking the connection to Spork",
  "gate.signedOut.title": "This browser is not signed in",
  "gate.signedOut.byUser.title": "You signed out",
  "gate.signedOut.ended.title": "Your session ended",
  "gate.signedOut.strapline": { flavoured: "Staff only", literal: "Sign-in needed" },
  "gate.signedOut.lead":
    "The workbench needs a session, and this browser has none. The command line signs a browser in with a link that works once.",
  "gate.signedOut.byUser.lead":
    "This browser holds no session any more. The theme and plain speech stay as you set them.",
  "gate.signedOut.ended.lead":
    "Spork does not know the session of this browser any more. A session ends 30 days after its last use, and when Spork did not stop cleanly.",
  "gate.signedOut.step": "Run this on this machine. It opens the workbench, signed in.",
  "gate.code.title": "This sign-in link did not work",
  "gate.code.strapline": { flavoured: "Already picked up", literal: "Used, or too old" },
  "gate.code.lead":
    "A sign-in link works once, and for 60 seconds. This one was used already, or it is older than that.",
  "gate.code.step": "Run the command again for a new link.",
  "gate.unreachable.title": "Spork does not answer",
  "gate.unreachable.strapline": { flavoured: "The kitchen is dark", literal: "No answer at this address" },
  "gate.unreachable.lead":
    "Nothing answers at {host}. Spork is most likely not running. A machine that is very busy, such as while a model loads, can also be slow to answer.",
  "gate.unreachable.step": "Start Spork with this command. The session of this browser is kept.",
  "gate.unreachable.retrying": "Trying again by itself",
  "gate.notSpork.title": "Another program answers at this address",
  "gate.notSpork.strapline": "Nothing was sent to it",
  "gate.notSpork.lead":
    "A program at {host} answered, but it could not prove that it is your Spork. The workbench sent it nothing: no session and no sign-in.",
  "gate.notSpork.step": "This command finds your Spork, checks it the same way, and opens the workbench at its own address.",
  "gate.notSpork.retry": "If Spork has just started again at this address, try again.",
  "gate.unsupported.title": "This browser cannot check Spork",
  "gate.unsupported.strapline": "The Web Crypto API is missing",
  "gate.unsupported.lead":
    "Before the workbench sends its session, it checks with the Web Crypto API of the browser that Spork is the program that answers. This browser does not offer it to this page.",
  "gate.unsupported.detail":
    "A browser offers it to a page at 127.0.0.1, and the workbench needs Edge 123, Chrome 123, Firefox 121 or Safari 17.5, or a later version.",
  "gate.unsupported.step": "This command opens the workbench at its own address, in the default browser.",

  // Actions. A control says what it does, as a literal verb.
  "action.signOut": "Sign out",
  "action.tryAgain": "Try again",
  "action.copy": "Copy",
  "action.backHome": "Back to Home",
  "action.openModels": "Open Models",
  "action.openDoctor": "Open Doctor",
  "action.runAgain": "Run again",
  "action.copyReport": "Copy the report as text",
  "action.showEvidence": "Show evidence",
  "action.hideEvidence": "Hide evidence",
  "action.previewFix": "Preview the fix",
  "action.applyFix": "Apply the fix",
  "action.cancel": "Cancel",
  "action.undo": "Undo",
  "action.close": "Close",
  "action.dismiss": "Dismiss",
  "action.reload": "Reload",
  "action.load": "Load",
  "action.unload": "Unload",
  "action.openChat": "Open Chat",
  "action.openServe": "Open Serve",
  "action.reloadLog": "Reload log",
  "action.send": "Send",
  "action.stop": "Stop",
  "action.newConversation": "New conversation",
  "action.save": "Save",
  "action.add": "Add",
  "action.remove": "Remove",
  "action.scanAgain": "Scan again",
  "action.clearFilters": "Clear filters",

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
  "unit.seconds": "s",
  "unit.tokensPerSecond": "tok/s",

  // Usage.
  "usage.span": "Span",
  "usage.span.today": "Today",
  "usage.span.week": "7 days",
  "usage.span.month": "30 days",
  "usage.totals.title": "Totals",
  "usage.totals.requests": "Requests",
  "usage.totals.errors": "Errors",
  "usage.totals.prompt": "Prompt tokens",
  "usage.totals.cached": "Cached prompt tokens",
  "usage.totals.output": "Output tokens",
  "usage.totals.cache": "Cache efficiency",
  "usage.totals.cacheHint": "Cache efficiency is the share of prompt tokens that the engine read from its cache.",
  "usage.models.title": "Tokens by model",
  "usage.models.caption": "Tokens by model in the chosen span",
  "usage.models.legend":
    "The bar of each row is its share of all tokens in the span: hatched for prompt tokens, solid for output tokens.",
  "usage.requests.title": "Request log",
  "usage.requests.caption": "The request log keeps the last {count} requests. Newest first.",
  "usage.requests.partsHint":
    "Load wait, first token and total are times from the start of the request: the wait for the model to load, the first token of the reply, and its end.",
  "usage.requests.speedHint":
    "Decode speed is the output tokens after the first, over the time from the first token to the last, as the gateway measured them on this machine. A reply that was not streamed has no first-token time and no decode speed.",
  "usage.col.model": "Model",
  "usage.col.requests": "Requests",
  "usage.col.prompt": "Prompt tokens",
  "usage.col.cached": "Cached tokens",
  "usage.col.output": "Output tokens",
  "usage.col.cache": "Cache efficiency",
  "usage.col.share": "Share of tokens",
  "usage.col.time": "Time",
  "usage.col.api": "API",
  "usage.col.status": "Status",
  "usage.col.loadWait": "Load wait",
  "usage.col.firstToken": "First token",
  "usage.col.total": "Total",
  "usage.col.speed": "Decode speed",
  "usage.col.key": "Key",
  "usage.cell.none": "None",
  "usage.api.openaiChat": "OpenAI chat",
  "usage.api.openaiCompletions": "OpenAI completions",
  "usage.api.anthropicMessages": "Anthropic messages",
  "usage.api.other": "Other",
  "usage.reading": "Reading the usage",
  "usage.failed": "The usage could not be read.",
  "usage.empty.title": "No requests yet",
  "usage.empty.hint":
    "Each request that a client sends through the gateway, and each chat on the Chat page, adds its numbers here. Spork keeps counts and times only, never the text of a prompt or a reply.",
  "usage.history.off.title": "The usage history is off",
  "usage.history.off.body":
    "Spork keeps no hourly totals, so the totals and the tokens by model stay empty. The request log still shows the last requests until Spork stops. To turn the history on, run this command, then start Spork again.",
  "usage.history.off.command": "Turn the usage history on",
  "usage.history.retention": "Spork keeps the hourly totals for {days} days.",
  "usage.grid.later": "A grid of the hours of each day comes in a later version.",
  "usage.clear.title": "Clear the usage history?",
  "usage.clear.body": "This removes the request log and every hourly total from this machine. It cannot be undone.",
  "usage.cleared": "Cleared. The request log and the usage history are empty.",
  "usage.clear.failed": "The usage history was not cleared.",
  "usage.notAvailable.title": "Usage is not available",
  "usage.notAvailable.body":
    "This Spork runs without the service that records usage. Start Spork again. If this stays, the daemon log says why the service did not start.",
  "action.clearUsage": "Clear usage",
  "action.clear": "Clear",
} as const satisfies Record<string, Entry>;

/** A key of the string table. */
export type StringKey = keyof typeof table;
