// The key store of the tests: one map, in memory. jsdom has no IndexedDB, so
// the tests keep the keys here. The map is emptied after each test, as the
// browser of a new page would have an empty store.

import type { KeyStore, SessionKeys } from "../api/keyStore";

const keys = new Map<string, SessionKeys>();

/** Returns a key store over the map of the tests. */
export function memoryKeyStore(): KeyStore {
  return {
    async load(id) {
      return keys.get(id) ?? null;
    },
    async save(record) {
      keys.set(record.id, record);
    },
    async remove(id) {
      keys.delete(id);
    },
  };
}

/** Empties the map. The test setup calls it after each test. */
export function resetKeyStore(): void {
  keys.clear();
}

/** The number of key sets that the map holds. For the tests of the store. */
export function keyStoreSize(): number {
  return keys.size;
}

/** The records that the map holds, as the store keeps them. */
export function storedRecords(): SessionKeys[] {
  return [...keys.values()];
}
