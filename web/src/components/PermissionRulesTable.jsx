import React from "react";
import { formatPermissionRule } from "../lib/sandboxPermissionRules";

const columns = [
  ["apiGroups", "API groups"],
  ["resources", "Resources"],
  ["verbs", "Verbs"],
  ["resourceNames", "Resource names"],
];

export function PermissionRulesTable({ rules = [] }) {
  return (
    <div className="mt-3 overflow-x-auto rounded-md border border-border">
      <table className="w-full min-w-[560px] table-fixed text-left text-xs">
        <thead className="bg-muted/50 text-muted-foreground">
          <tr>{columns.map(([key, label]) => <th key={key} className="px-3 py-2 font-medium">{label}</th>)}</tr>
        </thead>
        <tbody>
          {rules.map((rule, index) => {
            const formatted = formatPermissionRule(rule);
            return <tr key={index} className="border-t border-border align-top">
              {columns.map(([key]) => <td key={key} className="break-words px-3 py-2">{formatted[key]}</td>)}
            </tr>;
          })}
          {rules.length === 0 && <tr><td colSpan={columns.length} className="px-3 py-3 text-muted-foreground">No rules.</td></tr>}
        </tbody>
      </table>
    </div>
  );
}
