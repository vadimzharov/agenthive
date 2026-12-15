import React from "react";
import { Card } from "../ui/card";
import { cn } from "../../lib/utils";
import { buildOwnerLabel, formatBuildDuration } from "./buildLogic.js";

function BuildStatus({ status }) {
  const style = {
    Pending: "bg-zinc-800 text-zinc-300",
    Running: "bg-sky-950 text-sky-300",
    Succeeded: "bg-teal-950 text-teal-300",
    Failed: "bg-red-950 text-red-300",
    Cancelled: "bg-zinc-800 text-zinc-400",
  }[status] || "bg-zinc-800 text-zinc-300";
  return <span className={cn("rounded-full px-2.5 py-0.5 text-xs font-medium", style)}>{status}</span>;
}

export function BuildsTab({ builds, onOpen, onAddToCatalog, catalog = [] }) {
  return (
    <Card className="overflow-hidden">
      <table className="w-full text-sm">
        <thead className="bg-muted/40 text-left"><tr>
          <th className="p-3">Recipe</th><th className="p-3">Tag</th><th className="p-3">Status</th>
          <th className="p-3">Started by</th><th className="p-3">Started</th><th className="p-3">Duration</th><th className="p-3"></th>
        </tr></thead>
        <tbody>
          {builds.map((build) => {
            const inCatalog = catalog.some((entry) => entry.sourceBuild === build.id);
            return <tr key={build.id} className="border-t border-border hover:bg-muted/20">
            <td className="p-3"><button className="font-medium hover:text-accent" onClick={() => onOpen(build)}>{build.recipe}</button></td>
            <td className="p-3 font-mono text-xs">{build.tag}</td>
            <td className="p-3"><BuildStatus status={build.status} /></td>
            <td className="p-3">{buildOwnerLabel(build.startedBy)}</td>
            <td className="p-3">{build.startedAt ? new Date(build.startedAt).toLocaleString() : "—"}</td>
            <td className="p-3">{formatBuildDuration(build.startedAt, build.finishedAt)}</td>
            <td className="p-3 text-right whitespace-nowrap">{build.status === "Succeeded" && (inCatalog
              ? <span className="text-xs text-muted-foreground">In toolbox images</span>
              : <button type="button" className="text-xs text-accent hover:underline" onClick={() => onAddToCatalog(build)}>Add to toolbox images</button>)}</td>
          </tr>;
          })}
        </tbody>
      </table>
      {!builds.length && <p className="p-4 text-sm text-muted-foreground">No builds yet.</p>}
    </Card>
  );
}
