// Invented data for the screenshots of the site. Every model name, number,
// version and path here is made up. The only real names are public product
// names: the engines, the coding tools and the chip.

import type { DoctorReport, Engine, IntegrationList, Model, Vitals } from "../../../web/src/api/types.gen";
import {
  fakeDoctorReport,
  fakeInstance,
  fakeIntegration,
  fakeMeta,
  fakeModel,
  fakeVitals,
  type FakeDaemon,
} from "../../../web/src/test/fakeDaemon";

const GIB = 2 ** 30;
const gib = (n: number): number => Math.round(n * GIB);
const ago = (seconds: number): string => new Date(Date.now() - seconds * 1000).toISOString();

function models(): Model[] {
  const model = (id: string, name: string, engine: string, format: string, size: number, context: number, path: string, vision = false): Model => ({
    id, name, engine, format, size_bytes: gib(size), context_length: context, vision, demo: false, path,
  });
  return [
    model("mirepoix-9b", "Mirepoix 9B", "basalt", "basalt_pack", 6.1, 131_072, "/models/main/mirepoix-9b.basalt"),
    model("sorrel-30b-a3b", "Sorrel 30B-A3B", "basalt", "basalt_pack", 17.8, 262_144, "/models/main/sorrel-30b-a3b.basalt"),
    model("heron-7b-q4", "Heron 7B", "llamacpp", "gguf", 4.4, 32_768, "/models/more/heron-7b-Q4_K_M.gguf"),
    model("tansy-12b-vision", "Tansy 12B Vision", "vllm", "safetensors", 23.9, 65_536, "/models/more/tansy-12b-vision", true),
    fakeModel,
  ];
}

function engines(): Engine[] {
  const engine = (id: string, name: string, format: string, version: string, adopted: boolean, exe: string): Engine => {
    const folder = `/engines/${id}/${version}`;
    return {
      id, name, formats: [format], state: "working", folder, program: `${folder}/${exe}`, version, problem: "",
      installations: [{
        id: `${id}-${version}`, folder, program: `${folder}/${exe}`, version, adopted, health: "ok", problems: [],
        default: true, added_at: ago(86_400 * 9), checked_at: ago(3_600),
      }],
    };
  };
  return [
    engine("basalt", "Basalt", "basalt_pack", "0.9.1", false, "basalt.exe"),
    engine("llamacpp", "llama.cpp", "gguf", "b6120", true, "llama-server.exe"),
    engine("vllm", "vLLM", "safetensors", "0.11.0", true, "vllm.exe"),
  ];
}

function vitals(): Vitals[] {
  const list: Vitals[] = [];
  for (let i = 89; i >= 0; i--) {
    const wave = Math.sin(i / 6);
    list.push(fakeVitals({
      at: ago(i * 10),
      gpu: {
        name: "NVIDIA RTX Spark",
        utilization_percent: Math.round(38 + 22 * wave),
        memory_used_bytes: gib(23.4),
        memory_total_bytes: gib(64),
        temperature_celsius: Math.round(56 + 4 * wave),
        power_watts: Math.round((44 + 9 * wave) * 10) / 10,
      },
      memory: {
        available_bytes: gib(37.8),
        total_bytes: gib(63.6),
        commit_charge_bytes: gib(41.2),
        commit_limit_bytes: gib(127.6),
      },
      cpu_use_percent: Math.round(14 + 6 * wave),
      disks: [{ role: "home", free_bytes: gib(612), total_bytes: gib(1862) }],
      power: { source: "ac", battery_percent: 92 },
    }));
  }
  return list;
}

function doctorReport(): DoctorReport {
  return fakeDoctorReport({
    ran_at: ago(600),
    grade: "B",
    grade_reason: "One finding needs a look.",
    deductions: ["memory.pagefile"],
    groups: [
      {
        id: "memory",
        title: "Memory",
        findings: [
          {
            check: "memory.share", title: "GPU memory share", status: "ok",
            summary: "The firmware gives 64 GB of 128 GB to the GPU.", explanation: "",
            evidence: [{ label: "GPU share", value: "64 GB" }, { label: "Windows RAM", value: "63.6 GB" }], field_note: "",
          },
          {
            check: "memory.pagefile", title: "Page file", status: "warn",
            summary: "The page file is 16,384 MB. A 64 GB share needs at least 65,536 MB.",
            explanation: "Windows charges GPU memory to the commit limit. With a small page file, a load can fail while GPU memory is free. The fix sets the size of the page file, and takes effect after a restart.",
            evidence: [{ label: "page file", value: "16,384 MB" }, { label: "needed", value: "65,536 MB" }], field_note: "",
            fix: { id: "memory.pagefile.size", change: "Sets the page file to 65,536 MB.", needs_admin: true, applied: false },
          },
        ],
      },
      {
        id: "system",
        title: "This machine",
        findings: [
          {
            check: "driver.version", title: "NVIDIA driver", status: "ok",
            summary: "The NVIDIA driver 620.40 is on the branch R620.", explanation: "",
            evidence: [{ label: "driver", value: "620.40" }], field_note: "",
          },
          {
            check: "power.sleep", title: "Sleep", status: "ok",
            summary: "The laptop does not sleep on its own while it is plugged in.", explanation: "",
            evidence: [], field_note: "",
          },
          {
            check: "storage.space", title: "Model disk", status: "ok",
            summary: "612 GB of 1,862 GB is free on the model disk.", explanation: "",
            evidence: [{ label: "free", value: "612 GB" }], field_note: "",
          },
        ],
      },
    ],
  });
}

function integrations(): IntegrationList {
  return {
    integrations: [
      fakeIntegration(),
      fakeIntegration({
        id: "codex", title: "Codex", state: "applied",
        file: { path: "/home/example/.codex/config.toml", exists: true, format: "toml" },
        snippet: '[model_providers.spork]\nname = "Spork"\nbase_url = "http://127.0.0.1:7777/v1"\nenv_key = "SPORK_API_KEY"\n',
        key_in_file: false, key_variable: "SPORK_API_KEY", launch_command: "spork launch codex", key_name: "codex",
        backup: "/home/example/.spork/backups/codex-config.toml", applied_at: ago(86_400 * 2),
      }),
      fakeIntegration({
        id: "opencode", title: "OpenCode", state: "not_found",
        reason: "Spork did not find OpenCode on this machine. Install it, or copy the settings below by hand.",
        file: { path: "/home/example/.config/opencode/opencode.json", exists: false, format: "json" },
        key_in_file: false, key_variable: "SPORK_API_KEY",
      }),
    ],
    gateway_url: "http://127.0.0.1:7777",
    read_only: false,
  };
}

/** Fills the fake daemon with the invented state that the screenshots show. */
export function seed(daemon: FakeDaemon): void {
  daemon.meta = { ...fakeMeta, version: "0.1.0", features: ["daemon", "events", "engine_copies", "engine_install", "catalog", "hub", "downloads"] };
  daemon.models = models();
  daemon.engines = engines();
  daemon.vitals = vitals();
  daemon.doctorReport = doctorReport();
  daemon.integrationList = integrations();
  daemon.instances = [
    fakeInstance({
      id: "i-shot0001", engine: "basalt", engine_name: "Basalt", model: "mirepoix-9b", model_name: "Mirepoix 9B",
      served_name: "mirepoix-9b", state: "ready", progress: null, started_at: ago(1_260), ready_at: ago(1_246),
      load_seconds: 14.2, context_length: 32_768, last_used_at: ago(45),
    }),
  ];
}
