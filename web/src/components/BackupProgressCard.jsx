import React from "react";
import { Download } from "lucide-react";

export function BackupProgressCard({ instance }) {
  return (
    <section className="rounded-lg border border-border p-4">
      <div className="flex items-center gap-2 mb-2">
        <Download className="h-4 w-4 text-muted-foreground" />
        <h3 className="text-sm font-medium">Backing up</h3>
      </div>
      {instance.message && <p className="text-xs text-muted-foreground mb-2">{instance.message}</p>}
      <p className="text-xs text-muted-foreground">The file is in your browser&apos;s downloads. Closing this page doesn&apos;t stop it; cancelling the download in the browser does.</p>
    </section>
  );
}
