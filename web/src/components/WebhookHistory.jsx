import React, { useState } from "react";
import { Table, Thead, Th, Tbody, Tr, Td } from "./ui/table";
import { Badge } from "./ui/badge";
import { cn } from "../lib/utils";
import { visibleDeliveries } from "../lib/webhookList";

const RESULT_BADGE = {
  started: "bg-emerald-950 text-emerald-300",
  rejected: "bg-red-950 text-red-300",
  failed: "bg-red-950 text-red-300",
};

function formatTime(iso) {
  if (!iso) return "";
  const d = new Date(iso);
  return d.toLocaleString();
}

export function WebhookHistory({ webhook, onNavigate }) {
  const history = visibleDeliveries(webhook.status?.history);
  const ignored = webhook.status?.ignored || [];
  const [tab, setTab] = useState("deliveries");

  if (history.length === 0 && ignored.length === 0) {
    return <div className="text-muted-foreground text-sm py-2">No delivery history yet.</div>;
  }

  return (
    <div>
      <div className="flex gap-4 mb-2 border-b border-border">
        <button
          className={cn(
            "text-sm pb-2 -mb-px font-medium",
            tab === "deliveries"
              ? "text-accent border-b-2 border-accent"
              : "text-muted-foreground hover:text-foreground"
          )}
          onClick={() => setTab("deliveries")}
        >
          Deliveries ({history.length})
        </button>
        {ignored.length > 0 && (
          <button
            className={cn(
              "text-sm pb-2 -mb-px font-medium",
              tab === "ignored"
                ? "text-accent border-b-2 border-accent"
                : "text-muted-foreground hover:text-foreground"
            )}
            onClick={() => setTab("ignored")}
          >
            Ignored ({ignored.length})
          </button>
        )}
      </div>

      {tab === "deliveries" && (
        <Table>
          <Thead>
            <Tr>
              <Th>Time</Th>
              <Th>Result</Th>
              <Th>Variables</Th>
              <Th>Reason</Th>
              <Th>Agent / Task</Th>
            </Tr>
          </Thead>
          <Tbody>
            {history.slice(0, 20).map((entry, i) => (
              <Tr key={i}>
                <Td className="text-sm text-muted-foreground whitespace-nowrap">{formatTime(entry.time)}</Td>
                <Td>
                  <Badge className={cn("text-[10px]", RESULT_BADGE[entry.result] || "bg-zinc-800 text-zinc-300")}>
                    {entry.result.toUpperCase()}
                  </Badge>
                </Td>
                <Td className="text-sm font-mono text-muted-foreground">
                  {entry.variables ? Object.entries(entry.variables).map(([k, v]) => `${k}=${v}`).join(", ") : "—"}
                </Td>
                <Td className="text-sm text-muted-foreground">{entry.reason || "—"}</Td>
                <Td>
                  {entry.agentId ? (
                    <button
                      className="text-accent text-sm hover:underline"
                      onClick={() => onNavigate?.({ type: "agent", id: entry.agentId })}
                    >
                      {entry.agentId}
                      {entry.taskId && ` / ${entry.taskId}`}
                    </button>
                  ) : (
                    "—"
                  )}
                </Td>
              </Tr>
            ))}
          </Tbody>
        </Table>
      )}

      {tab === "ignored" && (
        <Table>
          <Thead>
            <Tr>
              <Th>Time</Th>
              <Th>Filter</Th>
              <Th>Value</Th>
            </Tr>
          </Thead>
          <Tbody>
            {ignored.slice(0, 20).map((entry, i) => (
              <Tr key={i}>
                <Td className="text-sm text-muted-foreground whitespace-nowrap">{formatTime(entry.time)}</Td>
                <Td className="text-sm font-mono">Filter #{entry.filter}</Td>
                <Td className="text-sm text-muted-foreground">{entry.value || "missing"}</Td>
              </Tr>
            ))}
          </Tbody>
        </Table>
      )}
    </div>
  );
}
