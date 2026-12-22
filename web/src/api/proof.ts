// The session proof, as the browser computes it. The constructions are
// defined in one place, the package comment of internal/api/proof/proof.go,
// and this file follows it byte for byte. Its test holds a copy of the test
// vectors of that package.
//
// It uses the SHA-256, HMAC and HKDF of sha256.ts, not crypto.subtle: a page
// on plain HTTP at an address of the network is not a secure context, and
// the browser offers it no crypto.subtle.

import { equalBytes, hkdfSha256, hmacSha256, sha256 } from "./sha256";

/** The number of random bytes in a challenge. */
export const CHALLENGE_BYTES = 32;
/** The number of bytes in the public ID of a session. */
export const SESSION_ID_BYTES = 16;
/** The number of bytes in a digest and in a proof: SHA-256. */
const DIGEST_BYTES = 32;

// Parts of the constructions. A change of one of them is a change of the
// protocol, made in the Go package first.
const MESSAGE_PREFIX = "spork-proof-v1\n";
const MESSAGE_SEPARATOR = "\n";
const SESSION_KEY_INFO = "spork session proof v1";
const SESSION_ACCESS_INFO = "spork session access v1";
const SESSION_ID_PREFIX = "spork-session-id-v1\n";

/** Bytes as the functions return them. */
type Bytes = Uint8Array<ArrayBuffer>;

const encoder = new TextEncoder();

function utf8(text: string): Bytes {
  return encoder.encode(text);
}

/** Returns the bytes in base64url without padding (RFC 4648, section 5). */
export function base64url(bytes: Uint8Array): string {
  let binary = "";
  for (const byte of bytes) {
    binary += String.fromCharCode(byte);
  }
  return btoa(binary).replace(/\+/g, "-").replace(/\//g, "_").replace(/=+$/, "");
}

/**
 * Reads base64url without padding that must hold exactly `size` bytes. It
 * returns null for any other text, also for one that a lax decoder would
 * take: a wrong length, padding, a character of another alphabet, or bits
 * after the last byte that are not zero.
 */
export function fromBase64url(text: string, size: number): Bytes | null {
  if (text.length !== Math.ceil((size * 4) / 3) || !/^[A-Za-z0-9_-]*$/.test(text)) {
    return null;
  }
  let binary: string;
  try {
    binary = atob(text.replace(/-/g, "+").replace(/_/g, "/"));
  } catch {
    return null;
  }
  const bytes = new Uint8Array(binary.length);
  for (let i = 0; i < binary.length; i++) {
    bytes[i] = binary.charCodeAt(i);
  }
  // The Go side decodes strictly. Two texts must not name one value.
  return bytes.length === size && base64url(bytes) === text ? bytes : null;
}

/** Returns the text with the letters A to Z in lower case, and every other character as it is. */
export function lowerAscii(text: string): string {
  return text.replace(/[A-Z]/g, (letter) => letter.toLowerCase());
}

/** Returns the bytes that a proof covers, for a challenge and the host that the page connected to. */
export function proofMessage(challenge: string, host: string): Bytes {
  return utf8(MESSAGE_PREFIX + challenge + MESSAGE_SEPARATOR + lowerAscii(host));
}

/** Returns a new challenge: 32 random bytes in base64url. */
export function newChallenge(fill: (bytes: Bytes) => Bytes): string {
  return base64url(fill(new Uint8Array(CHALLENGE_BYTES)));
}

/**
 * The key of the session proof. The key bytes are held by the function and
 * are in no field, as on the Go side: a formatter can print every field, and
 * it cannot look into a function.
 */
export interface SessionKey {
  /** Returns the HMAC-SHA-256 of the message under the key. */
  readonly mac: (message: Uint8Array) => Bytes;
}

/** Returns the digest of a session: SHA-256 over the bytes of the token text. */
export function sessionDigest(token: string): Bytes {
  return sha256(utf8(token));
}

/** Returns the public ID of a session: 16 bytes of SHA-256 over the prefix and the digest, in base64url. */
export function sessionId(digest: Uint8Array): string {
  const prefix = utf8(SESSION_ID_PREFIX);
  const input = new Uint8Array(prefix.length + digest.length);
  input.set(prefix);
  input.set(digest, prefix.length);
  return base64url(sha256(input).subarray(0, SESSION_ID_BYTES));
}

/** Returns the bytes of the key of the session proof: HKDF-SHA-256 over the digest, with the info text of the session proof. */
export function sessionKeyBytes(digest: Uint8Array): Bytes {
  return hkdfSha256(digest, new Uint8Array(0), utf8(SESSION_KEY_INFO), DIGEST_BYTES);
}

/** Returns the bytes of the access key: HKDF-SHA-256 over the digest, with the info text of the session access. */
export function accessKeyBytes(digest: Uint8Array): Bytes {
  return hkdfSha256(digest, new Uint8Array(0), utf8(SESSION_ACCESS_INFO), DIGEST_BYTES);
}

/** Derives the key of the session proof. */
export function sessionKey(digest: Uint8Array): SessionKey {
  const key = sessionKeyBytes(digest);
  return { mac: (message) => hmacSha256(key, message) };
}

/**
 * Derives the access key of a session. The page signs a run challenge with
 * it. The page keeps the key only in a non-extractable form, and this
 * function serves the tests and the fake daemon, which hold the key in
 * memory.
 */
export function accessKey(digest: Uint8Array): SessionKey {
  const key = accessKeyBytes(digest);
  return { mac: (message) => hmacSha256(key, message) };
}

/** Returns the proof under the key for the challenge and the host, in base64url. The fake daemon and the tests make proofs with it. */
export function signProof(key: SessionKey, challenge: string, host: string): string {
  return base64url(key.mac(proofMessage(challenge, host)));
}

/**
 * Reports whether `proof` is the proof under the key for the challenge and
 * the host. A proof that is not 32 bytes in strict base64url is wrong. The
 * comparison takes the same time for a right and a wrong proof.
 */
export function checkProof(key: SessionKey, challenge: string, host: string, proof: string): boolean {
  const mac = fromBase64url(proof, DIGEST_BYTES);
  if (!mac || !fromBase64url(challenge, CHALLENGE_BYTES)) {
    return false;
  }
  return equalBytes(mac, key.mac(proofMessage(challenge, host)));
}
