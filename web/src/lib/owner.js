// Display label for an instance owner subject (#226). Subjects are
// "none:" (unowned; "" on records from before #226), "local:<user>",
// "header:<user>" and "jwt:<issuer>#<sub>" -- the issuer is a URL that
// itself contains ":", so a jwt subject shows its <sub>, not what follows
// the first colon.
export function effectiveOwner(owner) {
  return owner || "none:";
}

export function ownerLabel(owner) {
  const o = effectiveOwner(owner);
  if (o === "none:") return "Unowned";
  if (o.startsWith("jwt:")) {
    const hash = o.lastIndexOf("#");
    return hash >= 0 ? o.slice(hash + 1) : o;
  }
  const colon = o.indexOf(":");
  return colon >= 0 ? o.slice(colon + 1) : o;
}
