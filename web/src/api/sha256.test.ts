import { describe, expect, test } from "vitest";

import { equalBytes, hkdfSha256, hmacSha256, sha256 } from "./sha256";

function hex(bytes: Uint8Array): string {
  return Array.from(bytes, (byte) => byte.toString(16).padStart(2, "0")).join("");
}

function fromHex(text: string): Uint8Array<ArrayBuffer> {
  return Uint8Array.from(text.match(/../g) ?? [], (pair) => parseInt(pair, 16));
}

function repeat(byte: string, count: number): Uint8Array<ArrayBuffer> {
  return new Uint8Array(count).fill(parseInt(byte, 16));
}

const encoder = new TextEncoder();

/** HKDF-SHA-256 of the test runner's crypto, for the comparisons. */
async function webHkdf(
  ikm: Uint8Array<ArrayBuffer>,
  salt: Uint8Array<ArrayBuffer>,
  info: Uint8Array<ArrayBuffer>,
  length: number,
): Promise<Uint8Array> {
  const key = await crypto.subtle.importKey("raw", ikm, "HKDF", false, ["deriveBits"]);
  return new Uint8Array(await crypto.subtle.deriveBits({ name: "HKDF", hash: "SHA-256", salt, info }, key, length * 8));
}

// The published vectors: FIPS 180-4 examples, RFC 4231 and RFC 5869. If one
// of them does not match, the code is wrong. Never change a vector.
describe("sha256", () => {
  test.each([
    ["", "e3b0c44298fc1c149afbf4c8996fb92427ae41e4649b934ca495991b7852b855"],
    ["abc", "ba7816bf8f01cfea414140de5dae2223b00361a396177a9cb410ff61f20015ad"],
    [
      "abcdbcdecdefdefgefghfghighijhijkijkljklmklmnlmnomnopnopq",
      "248d6a61d20638b8e5c026930c3e6039a33ce45964ff2167f6ecedd419db06c1",
    ],
  ])("gives the digest of %j", (message, digest) => {
    expect(hex(sha256(encoder.encode(message)))).toBe(digest);
  });

  test("gives the digest of a million a", () => {
    expect(hex(sha256(encoder.encode("a".repeat(1_000_000))))).toBe(
      "cdc76e5c9914fb9281a1c7e284d73e67f1809a48a497200e046d39ccc7112cd0",
    );
  });

  test("agrees with the crypto of the test runner for every length from 0 to 130", async () => {
    for (let length = 0; length <= 130; length++) {
      const data = crypto.getRandomValues(new Uint8Array(length));
      const want = new Uint8Array(await crypto.subtle.digest("SHA-256", data));
      expect(hex(sha256(data)), `length ${length}`).toBe(hex(want));
    }
  });
});

describe("hmacSha256", () => {
  test.each([
    {
      name: "RFC 4231 case 1",
      key: repeat("0b", 20),
      data: encoder.encode("Hi There"),
      mac: "b0344c61d8db38535ca8afceaf0bf12b881dc200c9833da726e9376c2e32cff7",
    },
    {
      name: "RFC 4231 case 2",
      key: encoder.encode("Jefe"),
      data: encoder.encode("what do ya want for nothing?"),
      mac: "5bdcc146bf60754e6a042426089575c75a003f089d2739839dec58b964ec3843",
    },
    {
      name: "RFC 4231 case 3",
      key: repeat("aa", 20),
      data: repeat("dd", 50),
      mac: "773ea91e36800e46854db8ebd09181a72959098b3ef8c122d9635514ced565fe",
    },
    {
      name: "RFC 4231 case 4",
      key: fromHex("0102030405060708090a0b0c0d0e0f10111213141516171819"),
      data: repeat("cd", 50),
      mac: "82558a389a443c0ea4cc819899f2083a85f0faa3e578f8077a2e3ff46729665b",
    },
    {
      name: "RFC 4231 case 6",
      key: repeat("aa", 131),
      data: encoder.encode("Test Using Larger Than Block-Size Key - Hash Key First"),
      mac: "60e431591ee0b67f0d8a26aacbf5b77f8e0bc6213728c5140546040f0ee37f54",
    },
    {
      name: "RFC 4231 case 7",
      key: repeat("aa", 131),
      data: encoder.encode(
        "This is a test using a larger than block-size key and a larger than block-size data. The key needs to be hashed before being used by the HMAC algorithm.",
      ),
      mac: "9b09ffa71b942fcb27635fbcd5b0e944bfdc63644f0713938a7f51535c3a35e2",
    },
  ])("gives the MAC of $name", ({ key, data, mac }) => {
    expect(hex(hmacSha256(key, data))).toBe(mac);
  });

  test("agrees with the crypto of the test runner for several key lengths", async () => {
    const message = crypto.getRandomValues(new Uint8Array(77));
    for (const length of [0, 1, 32, 63, 64, 65, 131]) {
      const keyBytes = crypto.getRandomValues(new Uint8Array(length));
      // The test runner refuses a key of zero length. A key of one zero byte
      // pads to the same 64 zero bytes as the empty key, so it stands in for it.
      const webKey = length === 0 ? new Uint8Array(1) : keyBytes;
      const key = await crypto.subtle.importKey("raw", webKey, { name: "HMAC", hash: "SHA-256" }, false, ["sign"]);
      const want = new Uint8Array(await crypto.subtle.sign("HMAC", key, message));
      expect(hex(hmacSha256(keyBytes, message)), `key length ${length}`).toBe(hex(want));
    }
  });
});

describe("hkdfSha256", () => {
  test("gives the output of RFC 5869 case A.1", () => {
    const okm = hkdfSha256(
      repeat("0b", 22),
      fromHex("000102030405060708090a0b0c"),
      fromHex("f0f1f2f3f4f5f6f7f8f9"),
      42,
    );
    expect(hex(okm)).toBe("3cb25f25faacd57a90434f64d0362f2a2d2d0a90cf1a5a4c5db02d56ecc4c5bf34007208d5b887185865");
  });

  test("gives the output of RFC 5869 case A.3, with an empty salt and an empty info", () => {
    const okm = hkdfSha256(repeat("0b", 22), new Uint8Array(0), new Uint8Array(0), 42);
    expect(hex(okm)).toBe("8da4e775a563c18f715f802a063c5a31b8a11f5c5ee1879ec3454e5f3c738d2d9d201395faa4b61a96c8");
  });

  // RFC 5869 case A.2 (80-byte inputs, 82 bytes out) is not copied here: its
  // bytes are not reproduced from memory. The same sizes go through the
  // crypto of the test runner instead.
  test("agrees with the crypto of the test runner for 80-byte inputs and 82 bytes of output", async () => {
    const ikm = Uint8Array.from({ length: 80 }, (_, i) => i);
    const salt = Uint8Array.from({ length: 80 }, (_, i) => 0x60 + i);
    const info = Uint8Array.from({ length: 80 }, (_, i) => 0xb0 + i);
    expect(hex(hkdfSha256(ikm, salt, info, 82))).toBe(hex(await webHkdf(ikm, salt, info, 82)));
  });

  test("agrees with the crypto of the test runner at the longest output, 8160 bytes", async () => {
    const ikm = repeat("0b", 22);
    const salt = fromHex("000102030405060708090a0b0c");
    const info = fromHex("f0f1f2f3f4f5f6f7f8f9");
    expect(hex(hkdfSha256(ikm, salt, info, 8160))).toBe(hex(await webHkdf(ikm, salt, info, 8160)));
  });

  test("refuses a length of zero and a length above 8160 bytes", () => {
    expect(() => hkdfSha256(repeat("0b", 22), new Uint8Array(0), new Uint8Array(0), 0)).toThrow(RangeError);
    expect(() => hkdfSha256(repeat("0b", 22), new Uint8Array(0), new Uint8Array(0), 8161)).toThrow(RangeError);
  });
});

describe("equalBytes", () => {
  test("compares the bytes and the length", () => {
    expect(equalBytes(Uint8Array.from([1, 2, 3]), Uint8Array.from([1, 2, 3]))).toBe(true);
    expect(equalBytes(Uint8Array.from([1, 2, 3]), Uint8Array.from([1, 2, 4]))).toBe(false);
    expect(equalBytes(Uint8Array.from([1, 2, 3]), Uint8Array.from([1, 2]))).toBe(false);
  });
});
