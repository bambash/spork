import { describe, expect, test } from "vitest";

import { memoryKeyStore } from "../test/keyStore";
import { browserKeyStore, checkSessionProof, importSessionKeys, sessionCredential } from "./keyStore";

// The vectors of internal/api/proof/proof_test.go, the same ones that
// proof.test.ts holds. The keys are made by Web Crypto here.
const vectorSessionToken = "ICEiIyQlJicoKSorLC0uLzAxMjM0NTY3ODk6Ozw9Pj8";
const vectorSessionID = "dj6Wt7EcokS60BUMF76kHw";
const vector = {
  challenge: "QEFCQ0RFRkdISUpLTE1OT1BRUlNUVVZXWFlaW1xdXl8",
  host: "127.0.0.1:7776",
  sessionProof: "qA2IeCV_mU1k42vi5Edf7lCIOLbLWQYHOfEroXAZ_Bo",
  credentialSignature: "RRcPrcHThXMZIMA2T5nNLhPEPRXbwUkyf0CEiyrR8t8",
};

const subtle = globalThis.crypto.subtle;

describe("the keys of a session", () => {
  test("give the public ID, and check and sign the vectors", async () => {
    const keys = await importSessionKeys(subtle, vectorSessionToken);
    expect(keys.id).toBe(vectorSessionID);
    expect(await checkSessionProof(subtle, keys, vector.challenge, vector.host, vector.sessionProof)).toBe(true);
    expect(await sessionCredential(subtle, keys, vector.challenge, vector.host)).toBe(
      `${vectorSessionID}.${vector.credentialSignature}`,
    );
  });

  test("refuse a proof for another host, and a proof that is not 32 bytes", async () => {
    const keys = await importSessionKeys(subtle, vectorSessionToken);
    expect(await checkSessionProof(subtle, keys, vector.challenge, "127.0.0.1:49152", vector.sessionProof)).toBe(false);
    expect(await checkSessionProof(subtle, keys, vector.challenge, vector.host, `${vector.sessionProof}=`)).toBe(false);
    expect(await checkSessionProof(subtle, keys, "short", vector.host, vector.sessionProof)).toBe(false);
  });

  test("cannot be exported: both keys are not extractable, and each has one use", async () => {
    const keys = await importSessionKeys(subtle, vectorSessionToken);
    expect(keys.check.extractable).toBe(false);
    expect(keys.access.extractable).toBe(false);
    expect(keys.check.usages).toEqual(["verify"]);
    expect(keys.access.usages).toEqual(["sign"]);
    await expect(subtle.exportKey("raw", keys.check)).rejects.toThrow();
    await expect(subtle.exportKey("raw", keys.access)).rejects.toThrow();
  });
});

describe("the key store of the browser", () => {
  test("holds nothing and keeps nothing when the browser has no IndexedDB", async () => {
    const store = browserKeyStore(() => undefined);
    expect(await store.load(vectorSessionID)).toBeNull();
    await expect(store.save(await importSessionKeys(subtle, vectorSessionToken))).rejects.toThrow();
    await expect(store.remove(vectorSessionID)).rejects.toThrow();
  });

  test("the memory store of the tests keeps the keys by ID, and forgets them on remove", async () => {
    const store = memoryKeyStore();
    const keys = await importSessionKeys(subtle, vectorSessionToken);
    await store.save(keys);
    expect(await store.load(keys.id)).toBe(keys);
    await store.remove(keys.id);
    expect(await store.load(keys.id)).toBeNull();
  });
});
