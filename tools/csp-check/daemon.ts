// The fake daemon of the browser check of the content security policy. The
// check serves the built workbench and answers its API from here. Nothing
// here talks to a real daemon, and nothing here opens a connection: the fake
// answers in memory.
//
// check.mjs bundles this file with Vite and imports the bundle. The fake is
// the one of the tests, with the invented data of the site screenshots. The
// check turns on the features that the seed leaves out, so that every page
// sends the requests that it sends in a real daemon.

import { FakeChats } from "../../web/src/test/fakeChats";
import { FakeDaemon, fakeNotification } from "../../web/src/test/fakeDaemon";
import { seed } from "../site-shots/workbench/seed";
import {
  EngineChecksumSigned,
  FitBasisCurrent,
  FitLabelFits,
  GatewayScopeInference,
  PrepJobDone,
  type EngineRelease,
  type EngineReleases,
  type FitListResponse,
  type PrepOverview,
} from "../../web/src/api/types.gen";

const GB = 1_073_741_824;

const daemon = new FakeDaemon();
seed(daemon);

// The features that the seed leaves out. Each one makes a page send its requests.
// "chats" comes from FakeChats.
daemon.meta = {
  ...daemon.meta,
  features: [...daemon.meta.features, "chat", "fit", "machine", "notifications", "update_check"],
};

const chats = new FakeChats(daemon);
// A reply with a heading, a list, a link, inline code, a code block and a table
// with a right-aligned column. A table cell takes its alignment from a style
// prop, which is what the policy could break.
chats.add({
  title: "Invented conversation",
  model: "Mirepoix 9B",
  messages: [
    { role: "user", content: "Show every part of a reply.", thinking: "", ended: "" },
    {
      role: "assistant",
      content: [
        "# A heading of the reply",
        "",
        "- A list item with `inline code`",
        "- A [link](https://example.invalid/) that the policy must not follow",
        "",
        "```",
        "a code block",
        "```",
        "",
        "| Column | Count |",
        "| :----- | ----: |",
        "| Invented | 42 |",
      ].join("\n"),
      thinking: "",
      ended: "done",
    },
  ],
});

// The fit list of the models and of the catalog variants: one entry each, all of them fitting.
const fitEntries = (ids: string[]): FitListResponse => ({
  models: ids.map((model) => ({ model, label: FitLabelFits, unavailable: null })),
  truncated: false,
  basis: FitBasisCurrent,
});
daemon.fitList = fitEntries(daemon.models.map((model) => model.id));
daemon.catalogFit = fitEntries(daemon.catalog.families.flatMap((family) => family.variants.map((variant) => variant.id)));

// One invented release for each engine that has an install route.
function releasesOf(engine: string, version: string): EngineReleases {
  const release: EngineRelease = {
    checksum: EngineChecksumSigned,
    version,
    tag: `v${version}`,
    published_at: "2026-01-01T00:00:00Z",
    prerelease: false,
    notes: "",
    notes_cut: false,
    signed: true,
    archive_bytes: 97_051_989,
    installed: false,
    newer: true,
    verified: true,
    installable: true,
    blocked: "",
  };
  return {
    channel: "",
    engine,
    platform: "windows-arm64",
    checked_at: "2026-01-01T00:00:00Z",
    check_error: "",
    default_version: version,
    repository: "example/invented",
    trust: "verified",
    default_comparable: true,
    latest: version,
    can_install: true,
    install: { advanced: false, needs_confirm: false, download_bytes: 97_051_989, disk_bytes: 0, minutes: 0, hosts: [], unpinned_packages: false },
    releases: [release],
  };
}
daemon.engineReleases.llamacpp = releasesOf("llamacpp", "b6130");
daemon.engineReleases.vllm = releasesOf("vllm", "0.11.1");

// One invented key. The type holds no key value, so none is in the fake.
daemon.gatewayKeys = {
  keys: [
    {
      id: "k-0a1b2c3d",
      name: "Invented key",
      scope: GatewayScopeInference,
      created_at: "2026-01-01T00:00:00Z",
      last_used_at: null,
    },
  ],
};

// The prep overview: one recipe, one source, and one finished job. Invented values.
const prep: PrepOverview = {
  engine: { version: "0.10.0", converter: "ready" },
  recipes: [
    { id: "gguf-deepseek41", source: "gguf", architectures: ["deepseek"], engine_versions: ["0.10.0"], measured: false, field_notes: [] },
  ],
  sources: [
    {
      model_id: "gguf-tern-9b-0a1b2c3d",
      title: "Tern 9B",
      source: "gguf",
      size_bytes: 5 * GB,
      architecture: "deepseek",
      recipes: ["gguf-deepseek41"],
    },
  ],
  jobs: [
    {
      id: "p-0a1b2c3d4e5f",
      model_id: "gguf-tern-9b-0a1b2c3d",
      source_title: "Tern 9B",
      recipe_id: "gguf-deepseek41",
      engine_version: "0.10.0",
      output_name: "tern-9b-basalt",
      output_path: "/models/main/tern-9b-basalt.basalt",
      state: PrepJobDone,
      phase: "",
      done_bytes: 5 * GB,
      total_bytes: 5 * GB,
      section: "",
      log_tail: [],
      warnings: [],
      code: "",
      message: "",
      detail: "",
      pack_bytes: 4 * GB,
      started_at: "2026-01-01T00:00:00Z",
      ended_at: "2026-01-01T00:10:00Z",
    },
  ],
};
daemon.prep = prep;

daemon.notifications = [fakeNotification()];

/** The fake daemon, for the check to set its host and its state. */
export const fake = daemon;

/** Answers a request to the API. The path holds the query string. */
export const fetch = (path: string, init: RequestInit): Promise<Response> => chats.fetch(path, init);
