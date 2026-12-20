# Spork roadmap

The plan from an empty repository to the first public release. The tracker on the forge is
the source of truth for the state of each issue. This file holds the shape: milestones,
exit gates, the order of work, and the open decisions.

- Design: [design.md](design.md). Machine knowledge: [field-notes.md](field-notes.md).
  Look and voice: [brand.md](brand.md). Working rules: [../AGENTS.md](../AGENTS.md).
- An issue in a later milestone is short on purpose. It gets its detailed plan as a
  comment when its wave starts, against the code as it is then.

## Milestones

| Milestone | Goal | Exit gate |
|---|---|---|
| **M0 Walking skeleton** | One thin slice through every layer. | With `spork serve --demo`, the workbench opens, loads the demo model, and chats with it through the gateway. CI is green. A rolling pre-release holds the Windows Arm64 archive. |
| **M1 Machine** | Spork knows the machine and protects it. | On the reference machine, Home shows live vitals and the memory plate; Doctor reports the memory share, page file, driver, power and storage findings with a grade; the sleep guard and the throttle guard hold while the demo model is loaded and release after. |
| **M2 Engines** | Spork installs, adopts, updates and rolls back engines. | Basalt, llama.cpp and vLLM are each adopted from an existing install and reported healthy. A managed install of Basalt and of llama.cpp completes from an empty folder, with verification. An update is offered, installed beside the old version, and rolled back. |
| **M3 Models** | One library, a catalog, and downloads. | The library shows packs, GGUF builds and checkpoints from several folders as families. Each has a fit label with its arithmetic. A catalog model downloads, resumes after a stop, verifies, and appears in the library. |
| **M4 Serve** | Real serving. | A real model loads through a recipe with admission control, serves the OpenAI and Anthropic APIs through the gateway with a key, unloads when idle, and loads again on demand. Chat, bench and usage work against it. Verified live on the reference machine. |
| **M5 Experience** | A new owner succeeds without help. | First-run setup takes a clean profile to a served model. Plain speech works. Failures give a next step. The accessibility pass is done. |
| **M6 Desktop** | Spork is an app. | Install with no administrator rights, tray icon, native window, start at sign-in, self-update from a signed feed, uninstall that leaves models alone. |
| **M7 Integrations and prep** | Spork connects the tools and prepares models. | Claude Code, Codex and OpenCode are set up in one step with backup and undo, and pass the compatibility test. A Basalt conversion runs to a working pack. |
| **M8 Public release** | Ready for strangers. | Docs, licence, notices, privacy statement, audit for machine specifics and secrets, tagged release pipeline, v0.1.0. |

## Issues

Numbers are tracker issue numbers. "Sup" means the supervisor does it; "HW" means it needs
a check on a real RTX Spark before it is merged.

### M0 Walking skeleton

| # | Issue | Depends on | Notes |
|---|---|---|---|
| 1 | Repository bootstrap: docs, CI, module skeleton | | Sup |
| 2 | Config: home directory, config file and defaults | 1 | |
| 3 | Daemon: lifecycle, single instance and run file | 2, 4, 7, 12 | |
| 4 | API: control-plane server, security and event stream | 2 | |
| 5 | Web UI: design tokens, app shell and embedded build | 3, 4 | Sup. Two pull requests: the design system and shell need nothing; the API client and live data need 3 and 4. |
| 6 | Engine: the engine contract and the fake engine | 1 | |
| 7 | Proc: process start, trees, identity and log capture | 1 | HW |
| 8 | Fleet: start, watch and stop one instance | 3, 4, 6, 7 | |
| 9 | Gateway: proxy to the running instance | 3, 4, 6, 8, 12 | |
| 10 | Web UI: Serve and Chat skeleton against the fake engine | 5, 9 | |
| 11 | CI: release archive and rolling pre-release | 1 | Sup |
| 100 | Config: a path for the session file, and no port 80 | 2, 4 | |
| 101 | CI: try the download of the type generator again | | Sup |

### M1 Machine

| # | Issue | Depends on | Notes |
|---|---|---|---|
| 12 | Winsys: Win32 bindings for power, processes and system facts | 7 | HW |
| 13 | Machine: hardware identity and the memory share | 3, 4, 12 | HW |
| 14 | Telemetry: live sampler and history | 13 | HW |
| 15 | Guard: sleep guard with the display rule | 8, 12 | HW |
| 16 | Guard: throttle guard for engine process trees | 8, 12 | HW |
| 17 | Guard: lid, suspend and battery policy | 15 | HW |
| 18 | Doctor: check framework, grade, journal and CLI | 3 | |
| 19 | Doctor: memory, driver and runtime checks | 13, 18 | HW |
| 20 | Doctor: power checks and reversible fixes | 12, 18 | HW |
| 21 | Doctor: storage and environment checks | 13, 18 | HW |
| 22 | Web UI: Home vitals and the memory plate | 5, 14 | |
| 23 | Web UI: Doctor page and the grade card | 5, 18 | |
| 82 | Config: owner-only access to the home folder on Windows | 2, 12 | HW |
| 87 | Proc: check a process identity without opening the process | 7, 12 | HW |
| 99 | Daemon: name the program that holds a port when a listener cannot bind | 3, 9, 12, 87 | HW |
| 102 | Units: one size formatter for Go, with cases shared with the workbench | 5 | |
| 116 | Home: refuse a home folder that another account can write to | 82 | HW |
| 120 | Gateway: should-fix items from the first review | 9 | |
| 123 | Daemon: serve the Basalt packs and the Basalt copy that are on the machine | 3, 8, 9, 26 | HW |
| 128 | Daemon: serve the GGUF and safetensors models and the llama.cpp and vLLM copies that are on the machine | 28, 30, 35, 123 | HW |

### M2 Engines

| # | Issue | Depends on | Notes |
|---|---|---|---|
| 24 | Fetch: verified resumable downloads and release feeds | 2 | |
| 25 | Engine manager: installations, channels and the registry | 3, 4, 6, 8 | |
| 26 | Basalt: adapter | 3, 6, 25 | HW |
| 27 | Basalt: managed install | 24, 26 | HW |
| 28 | llama.cpp: adapter with capability probe | 3, 6, 25 | HW |
| 29 | llama.cpp: managed install for both channels | 24, 28 | HW |
| 30 | vLLM: adapter for the Windows Arm64 port | 3, 6, 25 | HW |
| 31 | vLLM: managed install | 24, 30 | HW |
| 32 | Engine manager: update tracking, release notes and rollback | 24, 25 | |
| 33 | Doctor: engine health checks | 18, 25 | |
| 34 | Web UI: Engines page | 5, 25, 32 | |
| 105 | Fetch: lock a download across processes | 3, 24 | HW |
| 106 | Fetch: use the proxy settings of Windows | 12, 24 | HW |
| 107 | Fetch and store: shared file operations, cleanup after a crash, feed paging | 24, 82 | |
| 117 | Engine: write key files with a private access list of their own | 82 | HW |
| 119 | Proc: end every process of an engine when its first process has ended | 8 | HW |

### M3 Models

| # | Issue | Depends on | Notes |
|---|---|---|---|
| 35 | Models: format readers for packs, GGUF and safetensors | 1 | |
| 36 | Models: library scan, roots, families and variants | 3, 35 | |
| 37 | Fit: the memory fit model | 13, 35 | |
| 38 | Catalog: schema, embedded catalog and signed refresh | 24, 35 | |
| 39 | Hub: Hugging Face search and repo detail | 24 | |
| 40 | Hub: download manager | 39 | |
| 41 | Models: storage management and safe delete | 36 | |
| 42 | Web UI: Models page | 5, 36, 37 | |
| 43 | Web UI: Discover page and downloads | 5, 38, 40 | |
| 91 | Models: detect a GGUF file that is cut inside its tensor data | 35 | |

### M4 Serve

| # | Issue | Depends on | Notes |
|---|---|---|---|
| 44 | Recipe: launch settings, rules and the effective command line | 25, 38 | |
| 45 | Fleet: admission, load queue and failure classification | 8, 37, 44 | |
| 46 | Fleet: re-attach, idle unload, pinning and eviction | 45 | HW |
| 47 | Gateway: API keys, LAN mode and the path allow-list | 9 | |
| 48 | Gateway: load on demand, aliases and the model list | 46, 47 | |
| 49 | Usage: request log and usage history | 47 | |
| 50 | Bench: benchmark runner and results | 9 | |
| 51 | Web UI: Serve page, recipe editor and logs | 10, 44, 45 | |
| 52 | Web UI: Chat page | 10 | |
| 53 | Web UI: Bench and usage views | 49, 50 | |
| 54 | CLI: load, unload, ps, run, logs and keys | 45, 47 | |
| 55 | Proof: live engine verification on the reference machine | 26, 28, 30, 48 | Sup, HW, owner |

### M5 Experience

| # | Issue | Depends on | Notes |
|---|---|---|---|
| 56 | Web UI: first-run setup | 34, 43, 51 | |
| 57 | Web UI: string table and plain speech | 5 | |
| 58 | Web UI: settings | 47 | |
| 59 | Advisor: classify engine failures into next steps | 45 | |
| 60 | Web UI: notices, empty states and error states | 51 | |
| 61 | Web UI: accessibility, keyboard and layout pass | 56, 60 | Sup |
| 92 | Web UI: one content security policy, tightened and checked in a browser | 4, 5 | |

### M6 Desktop

| # | Issue | Depends on | Notes |
|---|---|---|---|
| 62 | Shell: tray icon and quick actions | 8, 12 | HW |
| 63 | Shell: native window with WebView2 | 62 | HW |
| 64 | Install: self-install, uninstall and start at sign-in | 62 | HW |
| 65 | Update: signed self-update | 24, 64 | HW |
| 66 | Shell: Windows notifications | 62 | HW |

### M7 Integrations and prep

| # | Issue | Depends on | Notes |
|---|---|---|---|
| 67 | Integrations: framework with backup, diff, undo and test | 47 | |
| 68 | Integrations: Claude Code, Codex and OpenCode, and `spork launch` | 67 | |
| 69 | Integrations: Continue, Cline, Aider, Zed and Open WebUI | 67 | |
| 70 | Integrations: agent compatibility self-test | 68 | |
| 71 | Prep: Basalt conversion jobs | 26, 36 | HW |
| 72 | Bench: compare two runs and apply the winner | 50, 44 | |

### M8 Public release

| # | Issue | Depends on | Notes |
|---|---|---|---|
| 73 | Docs: user guide, troubleshooting and security model | M5 | |
| 74 | Licence, notices and non-affiliation statement | | owner |
| 75 | Public-readiness audit | M7 | Sup |
| 76 | CI: tagged release pipeline and winget manifest | 65 | |
| 77 | Docs: device matrix and community verification | 73 | |
| 78 | v0.1.0 release checklist | 73 to 77 | Sup, owner |
| 95 | Workbench: a session that another page at the same address cannot copy | 4, 5, 62 | |

## Order of work

A wave lists the issues that can start when the waves before it are merged. Only a few
lanes build at once (the reference machine has little free RAM while a model is
loaded), so a large wave runs in parts. Inside a wave, an issue that depends on another
issue of the same wave starts after it.

An issue that builds a library and adds one block to the daemon can start before the
daemon lands. Its lane builds and tests the library, then rebases and adds the block.
Issues 8, 9, 13 and 25 work this way. The package of an adapter (issues 26, 28 and 30)
needs only the engine contract. The last part of an adapter is its one line in the
daemon's wiring, which waits for the daemon and the engine manager.

The "Depends on" column of the tables above lists the issues that must be merged before
the last part of an issue can merge. The wave table lists when the first part of an
issue can start.

| Wave | Issues | Why together |
|---|---|---|
| 0 | 1 | Everything needs the skeleton and CI. |
| 1 | 2, 5 (first half), 6, 7, 11 | No shared files. |
| 2 | 4, 8, 12, 24, 35 | The API is a library that needs only config. The fleet's package needs only the engine contract and the process package. The others are leaf packages. |
| 3 | 3, 9, 25, 26, 28, 30 | The daemon serves the API, so it comes after it. The fleet, the gateway and the engine manager add their daemon block when it lands. Adapters are independent of each other. An issue of an earlier milestone takes a free lane before them. |
| 4 | 5 (second half), 18, 100, 102 | The workbench client and the Doctor framework sit on the daemon and the API. 100 and 102 are small and touch no file of another lane. |
| 5 | 13, 82, 87 | |
| 6 | 10, 14, 15, 16, 99 | M0 closes when 10 lands. |
| 7 | 17, 19, 20, 21, 22, 23 | M1 closes. |
| 8 | 32, 36, 37, 91, 105, 106, 107 | |
| 9 | 27, 29, 31, 33, 34, 38, 39 | M2 closes. |
| 10 | 40, 41, 42, 43, 44 | M3 closes. |
| 11 | 45, 47, 50, 52 | |
| 12 | 46, 49, 51, 54 | |
| 13 | 48, 53, 55 | M4 closes with the live proof. |
| 14 | 56 to 61, 62, 92 | |
| 15 | 63 to 66, 67 | |
| 16 | 68 to 72 | |
| 17 | 73 to 78, 95 | |

## Files that many issues touch

Merge conflicts gather here. One lane at a time may change each of these; the others
rebase.

| File | Why it is shared |
|---|---|
| `internal/daemon/daemon.go` | Every service is wired here. Add one block per service and keep the order of the list. |
| `internal/api/routes.go` | Every route is registered here. One line per route. |
| `internal/api/apitypes/*.go` and `web/src/api/types.gen.ts` | Wire types. Regenerate after a rebase; never merge the generated file by hand. |
| `internal/cli/root.go` | Every command is registered here. |
| `web/src/app/routes.tsx` and `web/src/app/nav.ts` | Every page is registered here. |
| `web/src/strings/*.ts` | The string table. |
| `go.mod`, `go.sum`, `web/package.json`, `web/package-lock.json` | Dependencies. Add one, say why in the pull request. |

## Open decisions for the owner

| Decision | Default until decided | Needed by |
|---|---|---|
| Licence for the public release | The repository has no licence | M8 (issue 74) |
| A window for live engine tests on the reference machine | Tests use the fake engine; real engines are only observed | M2 hardware checks, M4 (issue 55) |
| Default ports 7775 (API) and 8765 (app) | As stated | M0 |
| Public home of the project and the module path | Module path `spork` | M8 |
| Code signing for the installer | Unsigned pre-releases | M8 (issue 76) |

## Device coverage

| Device | State |
|---|---|
| ASUS ProArt P16 (H7607BA), 128 GB, 96 GB GPU share | Reference machine |
| Other RTX Spark laptops | Untested. Issue 77 adds the way for owners to report results. |
