// Compute the paths kept during a restart, from agent definition and instance spec.

// Get the home directory for an agent type, as the instance chart uses it.
export function agentHome(agentType) {
  return "/home/" + agentType;
}

// Compute kept paths from definition and spec.
// Returns { kept: string[], deleted: string } for display.
// Skips paths that are inside another kept path (e.g. uploads inside data).
export function keptPaths(definition, spec) {
  const agentType = spec?.agentType || "opencode";
  const home = definition?.user?.home || agentHome(agentType);

  const paths = ["/workspace"];

  const configPath = definition?.paths?.config;
  if (configPath) paths.push(configPath);

  const dataPath = definition?.paths?.data;
  if (dataPath) paths.push(dataPath);

  const uploadsPath = definition?.paths?.uploads;
  if (uploadsPath) {
    // Don't add uploads if it's inside data
    if (!dataPath || !uploadsPath.startsWith(dataPath + "/")) {
      paths.push(uploadsPath);
    }
  }

  // Add keepHomeFolders
  const keepFolders = spec?.keepHomeFolders || [];
  for (const folder of keepFolders) {
    const fullPath = home + "/" + folder;
    // Don't add if it's already inside another kept path
    let dominated = false;
    for (const p of paths) {
      if (fullPath === p || fullPath.startsWith(p + "/")) {
        dominated = true;
        break;
      }
    }
    if (!dominated) {
      paths.push(fullPath);
    }
  }

  return {
    kept: paths,
    deleted: "Everything else in the home folder, /tmp, and running processes",
  };
}
