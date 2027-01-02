import React from "react";
import { Pencil, Trash2, RotateCcw } from "lucide-react";
import { Button } from "../ui/button";
import { Table, Thead, Th, Tbody, Tr, Td } from "../ui/table";
import {
  presetCondition,
  presetIsInvalid,
  presetHasHosts,
  presetRuleSummaries,
  presetUsers,
} from "./egressPresetHelpers";
import { EgressPresetBadge } from "./EgressPresetBadge";
import { opensInternetDirectly } from "./egressProxyFields.js";

export function EgressPresetsTable({ presets, onEdit, onDelete, onReset, attachDraft, onAttachChange, proxyMode = "off" }) {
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
    <div className="w-full min-w-0 max-w-full overflow-x-auto rounded-lg border border-border">
      <Table>
        <Thead>
          <Tr>
            <Th>Preset</Th>
            <Th>Attach</Th>
            <Th className="hidden md:table-cell">Allows</Th>
            {proxyMode !== "off" && <Th className="hidden md:table-cell">Skips the proxy for</Th>}
            <Th className="hidden md:table-cell">Used by</Th>
            <Th aria-label="Actions" />
          </Tr>
        </Thead>
        <Tbody>
          {presets.map((preset) => {
            const name = preset.metadata?.name || preset.name;
            const spec = preset.spec || preset;
            const invalid = presetIsInvalid(preset);
            const condition = presetCondition(preset);
            const hasHosts = presetHasHosts(preset);
            const direct = opensInternetDirectly(preset);
            const noProxyNames = spec.noProxy || preset.noProxy || [];
            const users = presetUsers(preset);
            const summaries = presetRuleSummaries(preset);

            return (
              <Tr key={name} className={invalid ? "opacity-60" : ""}>
                <Td>
                  <div className="font-medium">
                    {spec.displayName || name}
                    {preset.status?.seededHash && <span className="ml-2 rounded border border-sky-500/40 px-1.5 py-0.5 text-[10px] uppercase text-sky-500">Built-in</span>}
                    {hasHosts && <span className="ml-1 rounded border border-emerald-500/40 px-1.5 py-0.5 text-[10px] uppercase text-emerald-600">Cilium</span>}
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
                    {proxyMode !== "off" && direct && (
                      <span className="ml-1 inline-block whitespace-nowrap rounded border border-orange-500/40 px-1.5 py-0.5 text-[10px] uppercase text-orange-400">
                        {proxyMode === "required" ? "Not with the proxy" : "Around the proxy"}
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
                  <div className="mt-2 space-y-1 text-xs md:hidden">
                    <div><span className="font-medium">Allows: </span>{summaries.slice(0, 3).join("; ") || "No rules"}{summaries.length > 3 ? `; and ${summaries.length - 3} more` : ""}</div>
                    {proxyMode !== "off" && noProxyNames.length > 0 && <div className="break-words"><span className="font-medium">Skips the proxy for: </span>{noProxyNames.join(", ")}</div>}
                    <div><span className="font-medium">Used by: </span>{users.length ? users.join(", ") : "No agents"}</div>
                  </div>
                </Td>
                <Td>
                  {onAttachChange ? <select disabled={proxyMode === "required" && direct} aria-label={`Attach mode for ${name}`} className="rounded-md border border-border bg-background px-2 py-1 text-xs disabled:opacity-50" value={attachDraft?.[name] || spec.attach || "optional"} onChange={(event) => onAttachChange(name, event.target.value)}><option value="required">Required</option><option value="default">Default</option><option value="optional">Optional</option></select> : <EgressPresetBadge attach={spec.attach} />}
                </Td>
                <Td className="hidden md:table-cell">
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
                        No rules
                      </span>
                    )}
                  </div>
                </Td>
                {proxyMode !== "off" && (
                  <Td className="hidden text-sm text-muted-foreground md:table-cell">
                    {noProxyNames.length ? noProxyNames.map((n, i) => <React.Fragment key={n}>{i > 0 && " "}<code className="rounded bg-muted px-1 py-0.5 text-[11px]">{n}</code></React.Fragment>) : "—"}
                  </Td>
                )}
                <Td className="hidden text-sm text-muted-foreground md:table-cell">
                  {users.length ? users.join(" · ") : "—"}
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
