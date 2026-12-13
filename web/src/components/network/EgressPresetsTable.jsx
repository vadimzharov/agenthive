import React from "react";
import { Pencil, Trash2, RotateCcw } from "lucide-react";
import { Button } from "../ui/button";
import { Table, Thead, Th, Tbody, Tr, Td } from "../ui/table";
import {
  presetCondition,
  presetIsInvalid,
  presetRuleSummaries,
} from "./egressPresetHelpers";

export function EgressPresetsTable({ presets, onEdit, onDelete, onReset }) {
  if (!presets.length) {
    return (
      <div className="rounded-lg border border-dashed border-border p-8 text-center">
        <p className="text-sm text-muted-foreground">
          No egress presets are available.
        </p>
      </div>
    );
  }

  return (
    <div className="overflow-x-auto rounded-lg border border-border">
      <Table>
        <Thead>
          <Tr>
            <Th>Preset</Th>
            <Th>Attach</Th>
            <Th>Allows</Th>
            <Th>Used by</Th>
            <Th>
              <span className="sr-only">Actions</span>
            </Th>
          </Tr>
        </Thead>
        <Tbody>
          {presets.map((preset) => {
            const name = preset.metadata?.name || preset.name;
            const spec = preset.spec || preset;
            const invalid = presetIsInvalid(preset);
            const condition = presetCondition(preset);
            const users = Array.isArray(preset.usedBy)
              ? preset.usedBy
              : Array.isArray(preset.agents)
                ? preset.agents
                : null;
            const summaries = presetRuleSummaries(preset);

            return (
              <Tr key={name} className={invalid ? "opacity-60" : ""}>
                <Td>
                  <div className="font-medium">
                    {spec.displayName || name}
                    {preset.status?.seededHash && <span className="ml-2 rounded border border-sky-500/40 px-1.5 py-0.5 text-[10px] uppercase text-sky-500">Built-in</span>}
                    {invalid && (
                      <span className="ml-1 rounded border border-destructive/40 px-1.5 py-0.5 text-[10px] uppercase text-destructive">
                        Invalid
                      </span>
                    )}
                    {preset.status?.seededHash && preset.status?.newerBuiltInAvailable && (
                      <span className="ml-1 rounded border border-amber-500/40 px-1.5 py-0.5 text-[10px] text-amber-500">
                        Newer built-in available
                      </span>
                    )}
                  </div>
                  <div className="text-xs text-muted-foreground">
                    {name}
                    {invalid && condition?.message
                      ? ` · ${condition.message}`
                      : spec.description
                        ? ` · ${spec.description}`
                        : ""}
                  </div>
                </Td>
                <Td>
                  <span className={`rounded border px-2 py-1 text-xs uppercase ${spec.attach === "required" ? "border-amber-500/40 bg-amber-500/10 text-amber-500" : spec.attach === "default" ? "border-blue-500/40 bg-blue-500/10 text-blue-400" : "border-border bg-muted/30 text-muted-foreground"}`}>
                    {spec.attach || "optional"}
                  </span>
                </Td>
                <Td>
                  <div className="max-w-lg space-y-1 text-xs">
                    {summaries.length ? (
                      <>
                        {summaries.slice(0, 3).map((line, i) => (
                          <div key={i}>{line}</div>
                        ))}
                        {summaries.length > 3 && (
                          <div className="text-muted-foreground">
                            and {summaries.length - 3} more
                          </div>
                        )}
                      </>
                    ) : (
                      <span className="text-muted-foreground">
                        No standard rules
                      </span>
                    )}
                  </div>
                </Td>
                <Td className="text-sm text-muted-foreground">
                  {users === null
                    ? "Not reported"
                    : users.length
                      ? users.join(", ")
                      : "—"}
                </Td>
                <Td>
                  <div className="flex justify-end gap-1">
                    {preset.status?.newerBuiltInAvailable && (
                      <Button
                        variant="ghost"
                        size="icon"
                        title="Reset to built-in"
                        aria-label={`Reset ${name}`}
                        onClick={() => onReset(preset)}
                      >
                        <RotateCcw className="h-4 w-4" />
                      </Button>
                    )}
                    <Button
                      variant="ghost"
                      size="icon"
                      title="Edit preset"
                      aria-label={`Edit ${name}`}
                      onClick={() => onEdit(preset)}
                    >
                      <Pencil className="h-4 w-4" />
                    </Button>
                    <Button
                      variant="ghost"
                      size="icon"
                      title="Delete preset"
                      aria-label={`Delete ${name}`}
                      onClick={() => onDelete(preset)}
                    >
                      <Trash2 className="h-4 w-4 text-destructive" />
                    </Button>
                  </div>
                </Td>
              </Tr>
            );
          })}
        </Tbody>
      </Table>
    </div>
  );
}
