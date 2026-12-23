import React from "react";
import { Card } from "../ui/card";
import { Table, Thead, Th, Tbody, Tr, Td } from "../ui/table";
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
      <Table><Thead><Tr><Th>Recipe</Th><Th>Tag</Th><Th>Status</Th><Th>Started by</Th><Th>Started</Th><Th>Duration</Th><Th /></Tr></Thead><Tbody>
          {builds.map((build) => {
            const inCatalog = catalog.some((entry) => entry.sourceBuild === build.id);
            return <Tr key={build.id}>
            <Td><button className="font-medium hover:text-accent" onClick={() => onOpen(build)}>{build.recipe}</button></Td>
            <Td className="font-mono text-xs">{build.tag}</Td>
            <Td><BuildStatus status={build.status} /></Td>
            <Td>{buildOwnerLabel(build.startedBy)}</Td>
            <Td>{build.startedAt ? new Date(build.startedAt).toLocaleString() : "—"}</Td>
            <Td>{formatBuildDuration(build.startedAt, build.finishedAt)}</Td>
            <Td className="text-right whitespace-nowrap">{build.status === "Succeeded" && (inCatalog
              ? <span className="text-xs text-muted-foreground">In toolbox images</span>
              : <button type="button" className="text-xs text-accent hover:underline" onClick={() => onAddToCatalog(build)}>Add to toolbox images</button>)}</Td>
          </Tr>;
          })}
        </Tbody></Table>
      {!builds.length && <p className="p-4 text-sm text-muted-foreground">No builds yet.</p>}
    </Card>
  );
}
