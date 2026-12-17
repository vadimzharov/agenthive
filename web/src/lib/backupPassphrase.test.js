import { generatePassphrase } from "./backupPassphrase";

describe("generatePassphrase", () => {
  it("produces 8 groups of 4 base32 characters", () => {
    const pp = generatePassphrase();
    const parts = pp.split("-");
    expect(parts).toHaveLength(8);
    for (const part of parts) {
      expect(part).toHaveLength(4);
      expect(part).toMatch(/^[a-z2-7]{4}$/);
    }
  });

  it("is at least 39 characters long (8*4 + 7 dashes)", () => {
    expect(generatePassphrase().length).toBe(39);
  });

  it("produces different values on each call", () => {
    const a = generatePassphrase();
    const b = generatePassphrase();
    expect(a).not.toBe(b);
  });
});
