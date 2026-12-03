const suffixes = { n: -9, u: -6, m: -3, k: 3, K: 3, M: 6, G: 9, T: 12, P: 15, E: 18 };

// Compare the decimal and binary Kubernetes quantity forms without floating
// point rounding. Returns null for an empty or invalid quantity.
export function compareKubernetesQuantities(left, right) {
  const parse = (value) => {
    if (!value) return null;
    const match = /^([+-]?(?:\d+(?:\.\d*)?|\.\d+))([a-zA-Z]*)$/.exec(value.trim());
    if (!match) return null;
    const [, number, suffix] = match;
    let numerator = BigInt(number.replace(".", ""));
    let denominator = 1n;
    if (number.includes(".")) denominator = 10n ** BigInt(number.length - number.indexOf(".") - 1);
    if (/^[KMGTPE]i$/.test(suffix)) numerator *= 1024n ** BigInt(" KMGTPE".indexOf(suffix[0]));
    else if (suffix in suffixes) {
      const power = suffixes[suffix];
      if (power > 0) numerator *= 10n ** BigInt(power);
      else denominator *= 10n ** BigInt(-power);
    } else if (suffix !== "") return null;
    return [numerator, denominator];
  };
  const a = parse(left), b = parse(right);
  if (!a || !b) return null;
  const diff = a[0] * b[1] - b[0] * a[1];
  return diff < 0n ? -1 : diff > 0n ? 1 : 0;
}

export function isKubernetesQuantity(value) {
  return !value || compareKubernetesQuantities(value, value) !== null;
}
