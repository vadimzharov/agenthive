import React from "react";
import { Button } from "./ui/button";
import { opencodeUpgradeWarningText } from "../lib/opencodeUpgradeWarning.js";

export function OpencodeUpgradeWarning({ change, onBackUp, compact = false }) {
  const text = opencodeUpgradeWarningText(change);
  if (!text) return null;
  return (
    <div className={`rounded-md border border-amber-500/30 bg-amber-500/10 p-3 text-sm text-amber-200 ${compact ? "text-xs" : ""}`}>
      <p>{text}</p>
      {onBackUp && <Button type="button" size="sm" variant="secondary" className="mt-2" onClick={onBackUp}>Back up first</Button>}
    </div>
  );
}
