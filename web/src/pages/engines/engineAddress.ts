// The address of one engine on the Engines tab: `?engine=<id>&version=<v>`. The
// notifications write it, and the tab reads it.

import type { Engine, EngineRelease } from "../../api/types.gen";

/** The engine and the version that an address names. The version is empty when the address names none. */
export interface EngineAddress {
  readonly engine: string;
  readonly version: string;
}

/** Returns the engine that a query names, or null when it names none. */
export function engineAddressOf(search: string): EngineAddress | null {
  const query = new URLSearchParams(search);
  const engine = query.get("engine")?.trim() ?? "";
  if (engine === "") {
    return null;
  }
  return { engine, version: query.get("version")?.trim() ?? "" };
}

/**
 * Reports whether a version in an address is another version than the newest
 * release: one that no copy has, and that is not installed. Without a version
 * or a newest release, it names no other version.
 */
export function namesOtherVersion(
  version: string,
  engine: Engine,
  releases: readonly EngineRelease[],
  newest: EngineRelease | null,
): boolean {
  if (version === "" || newest === null || newest.version === version) {
    return false;
  }
  if (engine.installations.some((copy) => copy.version === version)) {
    return false;
  }
  return releases.find((release) => release.version === version)?.installed !== true;
}
