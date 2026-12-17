// Generate a cryptographically strong passphrase for backup encryption.
// 20 random bytes (160 bits) encoded as base32, split into 8 groups of 4.

const ALPHABET = "abcdefghijklmnopqrstuvwxyz234567";

export function generatePassphrase() {
  const buf = new Uint8Array(20);
  crypto.getRandomValues(buf);

  let result = "";
  let bits = 0;
  let sp = 0;

  for (const byte of buf) {
    bits = (bits << 8) | byte;
    sp += 8;
    while (sp >= 5) {
      sp -= 5;
      result += ALPHABET[(bits >> sp) & 0x1f];
    }
  }

  // result is exactly 32 chars (20 bytes * 8 bits / 5 bits per char).
  // Split into 8 groups of 4 separated by dashes.
  const groups = [];
  for (let i = 0; i < 8; i++) {
    groups.push(result.slice(i * 4, (i + 1) * 4));
  }
  return groups.join("-");
}
