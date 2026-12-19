// The session proof, as the browser computes it. The constructions are
// defined in one place, the package comment of internal/api/proof/proof.go,
// and this file follows it byte for byte. Its test holds a copy of the test
// vectors of that package.
//
// Every function takes the crypto of the browser as an argument, so a test
// can give it the crypto of Node and a browser without it can be refused
// before anything runs.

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
const SESSION_ID_PREFIX = "spork-session-id-v1\n";

/** Bytes that the crypto of the browser takes as input. */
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

/** Returns the digest of a session: SHA-256 over the bytes of the token text. */
export async function sessionDigest(subtle: SubtleCrypto, token: string): Promise<Bytes> {
  return new Uint8Array(await subtle.digest("SHA-256", utf8(token)));
}

/** Returns the public ID of a session: 16 bytes of SHA-256 over the prefix and the digest, in base64url. */
export async function sessionId(subtle: SubtleCrypto, digest: Bytes): Promise<string> {
  const prefix = utf8(SESSION_ID_PREFIX);
  const input = new Uint8Array(prefix.length + digest.length);
  input.set(prefix);
  input.set(digest, prefix.length);
  const sum = new Uint8Array(await subtle.digest("SHA-256", input));
  return base64url(sum.subarray(0, SESSION_ID_BYTES));
}

/**
 * Derives the key of the session proof: HKDF-SHA-256 over the digest, with a
 * salt of zero length and the info text of the session proof. The key is an
 * HMAC-SHA-256 key that cannot be exported, so no code of the page can read
 * its bytes.
 */
export async function sessionKey(subtle: SubtleCrypto, digest: Bytes): Promise<CryptoKey> {
  const base = await subtle.importKey("raw", digest, "HKDF", false, ["deriveKey"]);
  return subtle.deriveKey(
    { name: "HKDF", hash: "SHA-256", salt: new Uint8Array(0), info: utf8(SESSION_KEY_INFO) },
    base,
    { name: "HMAC", hash: "SHA-256", length: DIGEST_BYTES * 8 },
    false,
    ["sign", "verify"],
  );
}

/**
 * Reports whether `proof` is the proof under the key for the challenge and
 * the host. A proof that is not 32 bytes in strict base64url is wrong. The
 * crypto of the browser compares the bytes.
 */
export async function checkProof(
  subtle: SubtleCrypto,
  key: CryptoKey,
  challenge: string,
  host: string,
  proof: string,
): Promise<boolean> {
  const mac = fromBase64url(proof, DIGEST_BYTES);
  if (!mac || !fromBase64url(challenge, CHALLENGE_BYTES)) {
    return false;
  }
  return subtle.verify("HMAC", key, mac, proofMessage(challenge, host));
}
