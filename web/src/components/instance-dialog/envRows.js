// Build env-credential row data for the credentials section of InstanceDialog.
// Takes the list of attached IDs and their names, plus the loaded credentials,
// and returns an array of row objects (one per attached ID) that the renderer
// can use to decide whether a row is missing.
//
// Returns { id, name, missing, envKeys, shared, owner } for each row.
export function envRows(ids, names, envCreds) {
  return ids.map((id) => {
    const name = names[ids.indexOf(id)] || id;
    const cred = envCreds.find((c) => c.id === id);
    return {
      id,
      name,
      missing: !cred,
      envKeys: cred?.envKeys || [],
      shared: cred?.shared || false,
      owner: cred?.owner || null,
    };
  });
}
