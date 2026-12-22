// The keys of a workbench session, as the browser keeps them (docs/design.md
// 2.4). This is the only file of the page that uses Web Crypto's subtle and
// IndexedDB.
//
// A session has two HMAC keys, both made from the session token. The token
// itself is not kept: the page imports the keys, saves them, and drops the
// token. Both keys are not extractable. A script of the page can sign with
// the access key and check with the check key, and it cannot read their bytes.
// So a copy of the storage holds no key that works elsewhere.

import {
  accessKeyBytes,
  base64url,
  CHALLENGE_BYTES,
  fromBase64url,
  proofMessage,
  sessionDigest,
  sessionId,
  sessionKeyBytes,
} from "./proof";

/** The keys of one session. `id` is the public ID of the session. */
export interface SessionKeys {
  readonly id: string;
  /** Verifies the session proof of the daemon. It has the usage verify only. */
  readonly check: CryptoKey;
  /** Signs the run challenge. It has the usage sign only. */
  readonly access: CryptoKey;
}

/** Keeps the keys of the sessions, by the public ID of each session. */
export interface KeyStore {
  /** Returns the keys of the session, or null when there are none or the browser cannot read them. */
  load(id: string): Promise<SessionKeys | null>;
  /** Keeps the keys. It rejects when the browser cannot keep them. */
  save(keys: SessionKeys): Promise<void>;
  /** Removes the keys of the session. It rejects when the browser cannot remove them. */
  remove(id: string): Promise<void>;
}

const HMAC_SHA256 = { name: "HMAC", hash: "SHA-256" } as const;
const DATABASE = "spork";
const DATABASE_VERSION = 1;
const STORE = "session-keys";

/**
 * Makes the keys of the session of a token. The keys are not extractable,
 * and the token is not kept.
 */
export async function importSessionKeys(subtle: SubtleCrypto, token: string): Promise<SessionKeys> {
  const digest = sessionDigest(token);
  const check = await subtle.importKey("raw", sessionKeyBytes(digest), HMAC_SHA256, false, ["verify"]);
  const access = await subtle.importKey("raw", accessKeyBytes(digest), HMAC_SHA256, false, ["sign"]);
  return { id: sessionId(digest), check, access };
}

/**
 * Reports whether `proof` is the session proof of the daemon for the
 * challenge and the host. A proof that is not 32 bytes in strict base64url is
 * wrong.
 */
export async function checkSessionProof(
  subtle: SubtleCrypto,
  keys: SessionKeys,
  challenge: string,
  host: string,
  proof: string,
): Promise<boolean> {
  const mac = fromBase64url(proof, 32);
  if (!mac || !fromBase64url(challenge, CHALLENGE_BYTES)) {
    return false;
  }
  return subtle.verify("HMAC", keys.check, mac, proofMessage(challenge, host));
}

/**
 * Returns the credential of the session for one run of the daemon and one
 * host: the public ID, a dot, and the access signature of the run.
 */
export async function sessionCredential(
  subtle: SubtleCrypto,
  keys: SessionKeys,
  run: string,
  host: string,
): Promise<string> {
  const signature = await subtle.sign("HMAC", keys.access, proofMessage(run, host));
  return `${keys.id}.${base64url(new Uint8Array(signature))}`;
}

/**
 * Returns a key store in the IndexedDB of the browser. The factory gives
 * the database factory, or undefined in a browser without one.
 */
export function browserKeyStore(factory: () => IDBFactory | undefined): KeyStore {
  const open = (): Promise<IDBDatabase> =>
    new Promise<IDBDatabase>((resolve, reject) => {
      const idb = factory();
      if (!idb) {
        reject(new Error("The browser has no key store."));
        return;
      }
      const request = idb.open(DATABASE, DATABASE_VERSION);
      request.onupgradeneeded = () => {
        request.result.createObjectStore(STORE, { keyPath: "id" });
      };
      request.onsuccess = () => resolve(request.result);
      request.onerror = () => reject(new Error("The key store does not open."));
    });

  // Runs one request in its own transaction and closes the database after it.
  const run = async <T>(
    mode: IDBTransactionMode,
    action: (store: IDBObjectStore) => IDBRequest<T>,
  ): Promise<T> => {
    const db = await open();
    try {
      return await new Promise<T>((resolve, reject) => {
        const transaction = db.transaction(STORE, mode);
        const request = action(transaction.objectStore(STORE));
        transaction.oncomplete = () => resolve(request.result);
        transaction.onerror = () => reject(new Error("The key store failed."));
        transaction.onabort = () => reject(new Error("The key store stopped."));
      });
    } finally {
      db.close();
    }
  };

  return {
    async load(id) {
      try {
        const record = (await run("readonly", (store) => store.get(id))) as SessionKeys | undefined;
        return record && typeof record.id === "string" ? record : null;
      } catch {
        return null;
      }
    },
    async save(keys) {
      await run("readwrite", (store) => store.put(keys));
    },
    async remove(id) {
      await run("readwrite", (store) => store.delete(id));
    },
  };
}
