import YAML from "yaml";

// Minimal YAML↔AgentCapabilitySpec round-trip helpers.
// The API uses the Go v1alpha1 AgentCapabilitySpec as a JSON object.
// These helpers serialize/deserialize the spec to/from a YAML document
// (the same format as kubectl get agentcapability <id> -o yaml).

// Serialize a spec object to YAML string.
export function specToYaml(spec) {
  if (!spec) return "";
  return YAML.stringify(spec, { lineWidth: 0, indent: 2 });
}

// Parse YAML string back to a spec object.
// Returns { spec, error }.
export function yamlToSpec(yamlStr) {
  if (!yamlStr || !yamlStr.trim()) return { spec: null, error: null };
  try {
    const doc = YAML.parse(yamlStr);
    // The YAML may be the full CRD (with apiVersion/kind/metadata/spec)
    // or just the spec object.
    if (doc && typeof doc === "object" && "spec" in doc) {
      return { spec: doc.spec, error: null };
    }
    // Assume it's a bare spec object.
    return { spec: doc, error: null };
  } catch (err) {
    return { spec: null, error: err.message };
  }
}

// Validate that a YAML string is valid.
// Returns null on success, or { message, line, column } on error.
export function validateYaml(yamlStr) {
  if (!yamlStr || !yamlStr.trim()) return null;
  try {
    YAML.parse(yamlStr);
    return null;
  } catch (err) {
    const position = err.linePos?.[0];
    if (position) return { message: err.message, line: position.line, column: position.col };
    const m = /line (\d+) column (\d+)/i.exec(err.message);
    if (m) return { message: err.message, line: Number(m[1]), column: Number(m[2]) };
    return { message: err.message, line: null, column: null };
  }
}
