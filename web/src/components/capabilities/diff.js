// Pure LCS-based line diff. Returns an array of { type: "equal" | "added" | "removed", value: string }.
export function diffLines(oldLines, newLines) {
  const m = oldLines.length;
  const n = newLines.length;

  // LCS table
  const dp = Array.from({ length: m + 1 }, () => new Uint16Array(n + 1));
  for (let i = 1; i <= m; i++) {
    for (let j = 1; j <= n; j++) {
      if (oldLines[i - 1] === newLines[j - 1]) {
        dp[i][j] = dp[i - 1][j - 1] + 1;
      } else {
        dp[i][j] = Math.max(dp[i - 1][j], dp[i][j - 1]);
      }
    }
  }

  // Backtrack
  const result = [];
  let i = m, j = n;
  while (i > 0 || j > 0) {
    if (i > 0 && j > 0 && oldLines[i - 1] === newLines[j - 1]) {
      result.push({ type: "equal", value: oldLines[i - 1] });
      i--; j--;
    } else if (j > 0 && (i === 0 || dp[i][j - 1] >= dp[i - 1][j])) {
      result.push({ type: "added", value: newLines[j - 1] });
      j--;
    } else if (i > 0) {
      result.push({ type: "removed", value: oldLines[i - 1] });
      i--;
    }
  }
  result.reverse();
  return result;
}

// Group diff output into hunks: { header: string, lines: DiffLine[] }.
export function hunkify(diff) {
  const hunks = [];
  let current = null;

  for (const entry of diff) {
    if (!current) {
      current = { header: "", lines: [] };
    }

    if (entry.type === "equal") {
      if (current.lines.length === 0 && current.header === "") {
        // Start of context
        current.lines.push(entry);
        continue;
      }
      if (current.lines.length > 0) {
        // Trailing context — keep collecting
        current.lines.push(entry);
        continue;
      }
    }

    if (entry.type !== "equal") {
      // New change — start a hunk if needed
      if (current.lines.length === 0) {
        // Just starting — collect context first
        current.lines.push(entry);
      } else {
        hunks.push(current);
        current = { header: "", lines: [entry] };
      }
      continue;
    }

    // Equal line between changes — flush if we have changes
    if (current.lines.length > 0 && current.lines.some((l) => l.type !== "equal")) {
      hunks.push(current);
      current = { header: "", lines: [entry] };
    } else {
      current.lines.push(entry);
    }
  }

  if (current && current.lines.some((l) => l.type !== "equal")) {
    hunks.push(current);
  }

  // Build headers
  for (const hunk of hunks) {
    const firstChange = hunk.lines.find((l) => l.type !== "equal");
    if (firstChange) {
      const idx = hunk.lines.indexOf(firstChange);
      hunk.header = "@@ -1,1 +1,1 @@"; // simplified
    }
  }

  return hunks;
}
