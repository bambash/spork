// The notices of the About page. tools/notices.py writes the .gen.json files
// from the licence files of the components, so the page and NOTICE hold the
// same list. engines.json is written by hand: the engines are separate
// programs, and their licences cannot be read at build time.

import engineData from "./engines.json";
import goData from "./notices.go.gen.json";
import sporkData from "./notices.spork.gen.json";
import webData from "./notices.web.gen.json";

/** One licence file of a component. */
export interface LicenceText {
  readonly file: string;
  readonly text: string;
}

/** One third-party component, with its SPDX licence identifier and its licence files. */
export interface Component {
  readonly name: string;
  /** Empty for the Go standard library, whose version is the toolchain's. */
  readonly version: string;
  readonly licence: string;
  readonly texts: readonly LicenceText[];
}

/** The licence of Spork and the statement on names. */
export interface SporkNotice {
  readonly licence: string;
  readonly copyright: string;
  readonly statement: string;
  readonly text: string;
}

/** One engine that Spork works with. Null is a fact that is not recorded yet. */
export interface Engine {
  readonly name: string;
  readonly source: string | null;
  readonly licence: string | null;
  readonly spork: "installs" | "adopts";
}

/** The Go modules that the program links, with the standard library. */
export const programComponents: readonly Component[] = goData.components;

/** The npm packages and fonts that the workbench bundles. */
export const workbenchComponents: readonly Component[] = webData.components;

/** The licence of Spork. */
export const spork: SporkNotice = sporkData;

/** The engines, in the order of the table. */
export const engines: readonly Engine[] = engineData.engines.map(
  (engine): Engine => ({
    name: engine.name,
    source: engine.source,
    licence: engine.licence,
    spork: engine.spork === "installs" ? "installs" : "adopts",
  }),
);

/** The NVIDIA libraries that the install of Basalt downloads: the address of their licence. */
export interface DownloadedLibraries {
  readonly licence: string;
}

/** The cuBLAS libraries that the install of Basalt downloads when no copy on the machine has them. */
export const cublas: DownloadedLibraries = engineData.cublas;

/**
 * The licence that the shared data records for an engine, found by the engine
 * ID (its name in lower case). Null is a licence that is not recorded yet.
 * Undefined is an engine that the data has no entry for.
 */
export function engineLicence(id: string): string | null | undefined {
  const entry = engines.find((engine) => engine.name.toLowerCase() === id);
  return entry === undefined ? undefined : entry.licence;
}
