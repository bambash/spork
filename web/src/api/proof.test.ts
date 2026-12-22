import { describe, expect, test, vi } from "vitest";

import {
  accessKey,
  base64url,
  checkProof,
  fromBase64url,
  lowerAscii,
  newChallenge,
  sessionDigest,
  sessionId,
  sessionKey,
  signProof,
  type SessionKey,
} from "./proof";

// A copy of the vectors in internal/api/proof/proof_test.go. Change the two
// tables together. The inputs are bytes that count up: the session token is
// the base64url of 0x20 to 0x3f, the first challenge of 0x40 to 0x5f and the
// second one of 0x60 to 0x7f.
const vectorSessionToken = "ICEiIyQlJicoKSorLC0uLzAxMjM0NTY3ODk6Ozw9Pj8";
const vectorSessionDigest = "zwkx4Wi0nph1A8rxivb-JTtrPYKoEAjD6OHuZ8fI3FU";
const vectorSessionID = "dj6Wt7EcokS60BUMF76kHw";
const vectorProofs = [
  {
    challenge: "QEFCQ0RFRkdISUpLTE1OT1BRUlNUVVZXWFlaW1xdXl8",
    host: "127.0.0.1:7776",
    sessionProof: "qA2IeCV_mU1k42vi5Edf7lCIOLbLWQYHOfEroXAZ_Bo",
    credentialSignature: "RRcPrcHThXMZIMA2T5nNLhPEPRXbwUkyf0CEiyrR8t8",
  },
  {
    challenge: "QEFCQ0RFRkdISUpLTE1OT1BRUlNUVVZXWFlaW1xdXl8",
    host: "127.0.0.1:49152",
    sessionProof: "E4bIRcX6ubTPWoshmxVAAqj3HyosYz6ORZCzwsTm1XI",
    credentialSignature: "THUDOxSMbsnTsUSDYJMrVfUvpmyHINpaMHx6X4JxS6A",
  },
  {
    challenge: "YGFiY2RlZmdoaWprbG1ub3BxcnN0dXZ3eHl6e3x9fn8",
    host: "127.0.0.1:7776",
    sessionProof: "XZWKcdX4bB8rzfgxTnr8IC8UpBU3D8agEXhpbULo7oI",
    credentialSignature: "O-Uv1pVzovYWToWHCY74YOrOTpfhebCxIWM5zn-o7G0",
  },
  {
    challenge: "YGFiY2RlZmdoaWprbG1ub3BxcnN0dXZ3eHl6e3x9fn8",
    host: "127.0.0.1:49152",
    sessionProof: "ctSui9PckZsXNZc8S4tRSxLNPuOdGyDjiIRcSHVay9M",
    credentialSignature: "3Qg9PoDn0_iQLZpkoMSOWKfHv9UbM-mtT4RYuWmoBGU",
  },
] as const;

function counting(from: number): string {
  return base64url(Uint8Array.from({ length: 32 }, (_, i) => from + i));
}

function vectorKey(): SessionKey {
  return sessionKey(sessionDigest(vectorSessionToken));
}

describe("the vectors of the Go package", () => {
  test("have the inputs that the comment names", () => {
    expect(vectorSessionToken).toBe(counting(0x20));
    expect(vectorProofs[0].challenge).toBe(counting(0x40));
    expect(vectorProofs[2].challenge).toBe(counting(0x60));
  });

  test("give the digest and the public ID of the session", () => {
    const digest = sessionDigest(vectorSessionToken);
    expect(base64url(digest)).toBe(vectorSessionDigest);
    expect(sessionId(digest)).toBe(vectorSessionID);
  });

  test.each(vectorProofs)("give the session proof for $host and $challenge", (vector) => {
    const key = vectorKey();
    expect(signProof(key, vector.challenge, vector.host)).toBe(vector.sessionProof);
    expect(checkProof(key, vector.challenge, vector.host, vector.sessionProof)).toBe(true);
  });

  test.each(vectorProofs)("give the access signature for $host and $challenge", (vector) => {
    const access = accessKey(sessionDigest(vectorSessionToken));
    expect(signProof(access, vector.challenge, vector.host)).toBe(vector.credentialSignature);
    // The access key is not the session proof key.
    expect(signProof(vectorKey(), vector.challenge, vector.host)).not.toBe(vector.credentialSignature);
  });

  test("need no crypto.subtle: a page on plain HTTP has none", () => {
    vi.stubGlobal("crypto", { getRandomValues: (bytes: Uint8Array) => bytes });
    try {
      const key = sessionKey(sessionDigest(vectorSessionToken));
      expect(checkProof(key, vectorProofs[0].challenge, vectorProofs[0].host, vectorProofs[0].sessionProof)).toBe(
        true,
      );
    } finally {
      vi.unstubAllGlobals();
    }
  });
});

describe("checkProof", () => {
  const [first, second] = vectorProofs;

  test("refuses a proof for another host", () => {
    // A program on another port relays the challenge to the daemon: the
    // daemon's proof names its own host.
    expect(checkProof(vectorKey(), first.challenge, second.host, first.sessionProof)).toBe(false);
  });

  test("takes the host in any case of the letters A to Z", () => {
    expect(lowerAscii("LOCALHOST:7776")).toBe("localhost:7776");
    expect(lowerAscii("Ä")).toBe("Ä");
    expect(checkProof(vectorKey(), first.challenge, "127.0.0.1:7776".toUpperCase(), first.sessionProof)).toBe(true);
  });

  test("refuses a wrong proof, a proof for another challenge and a missing proof", () => {
    const key = vectorKey();
    const flipped = (first.sessionProof[0] === "A" ? "B" : "A") + first.sessionProof.slice(1);
    expect(checkProof(key, first.challenge, first.host, flipped)).toBe(false);
    expect(checkProof(key, vectorProofs[2].challenge, first.host, first.sessionProof)).toBe(false);
    expect(checkProof(key, first.challenge, first.host, "")).toBe(false);
  });

  test("refuses a proof under the key of another session", () => {
    const other = sessionKey(sessionDigest(counting(0x00)));
    expect(checkProof(other, first.challenge, first.host, first.sessionProof)).toBe(false);
  });

  test("refuses a proof that is not strict base64url", () => {
    const key = vectorKey();
    for (const proof of [
      `${first.sessionProof}=`,
      first.sessionProof.replace(/_/g, "/"),
      `${first.sessionProof.slice(0, -1)}p`,
      first.sessionProof.slice(1),
    ]) {
      expect(checkProof(key, first.challenge, first.host, proof), proof).toBe(false);
    }
  });
});

describe("fromBase64url", () => {
  test("reads what base64url writes", () => {
    const bytes = Uint8Array.from({ length: 32 }, (_, i) => 255 - i);
    expect(fromBase64url(base64url(bytes), 32)).toEqual(bytes);
  });

  test("refuses a text with bits after the last byte", () => {
    // "AB" and "AA" would both read as the one byte 0x00 in a lax decoder.
    expect(fromBase64url("AA", 1)).toEqual(new Uint8Array([0]));
    expect(fromBase64url("AB", 1)).toBeNull();
  });

  test("refuses another length, padding and line breaks", () => {
    expect(fromBase64url("AAA", 1)).toBeNull();
    expect(fromBase64url("AA==", 1)).toBeNull();
    expect(fromBase64url("A\nA", 1)).toBeNull();
  });
});

describe("newChallenge", () => {
  test("is 32 bytes of the random source in base64url", () => {
    const challenge = newChallenge((bytes) => bytes.fill(0x40));
    expect(challenge).toHaveLength(43);
    expect(fromBase64url(challenge, 32)).toEqual(new Uint8Array(32).fill(0x40));
  });
});
