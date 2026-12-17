import React, { useCallback, useEffect, useState } from "react";
import { ArrowUpToLine, FileText, Trash2 } from "lucide-react";
import { Button } from "./ui/button";
import { api } from "../lib/api";

// Shows a pending restore upload in the tile with Continue and Discard.
export function PendingUpload({ upload, onDiscard, onContinue }) {
  const size = upload?.size;
  const createdAt = upload?.createdAt;

  const formatSize = (bytes) => {
    if (!bytes) return "";
    if (bytes < 1024) return `${bytes} B`;
    if (bytes < 1024 * 1024) return `${Math.round(bytes / 1024)} KiB`;
    return `${(bytes / (1024 * 1024)).toFixed(1)} MiB`;
  };

  const formatTime = (ts) => {
    if (!ts) return "";
    const d = new Date(ts);
    return d.toLocaleString();
  };

  return (
    <div className="mt-4 rounded-md border border-amber-500/30 bg-amber-500/6 p-3 text-xs text-amber-200">
      <div className="flex items-start gap-2">
        <FileText className="h-3.5 w-3.5 mt-0.5 flex-none" />
        <div className="flex-1">
          <span className="font-semibold">Pending restore upload</span>
          {size && <span> · {formatSize(size)}</span>}
          {createdAt && <span> · {formatTime(createdAt)}</span>}
          <p className="text-[11px] opacity-80 mt-1">A backup file was uploaded but the restore wasn't completed. Continue to preview it, or discard it.</p>
        </div>
      </div>
      <div className="flex gap-2 mt-3">
        <Button size="sm" onClick={onContinue}>
          <ArrowUpToLine className="h-3.5 w-3.5" /> Continue
        </Button>
        <Button size="sm" variant="secondary" onClick={onDiscard}>
          <Trash2 className="h-3.5 w-3.5" /> Discard
        </Button>
      </div>
    </div>
  );
}
