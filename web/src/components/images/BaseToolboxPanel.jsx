import React from "react";
import { Card } from "../ui/card";
import { Input } from "../ui/input";
import { Field } from "../ui/label";
import { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from "../ui/select";
import { baseToolboxSourceValue } from "./recipeLogic.js";

export function BaseToolboxPanel({ recipe, toolboxCatalog, credentials, buildHistory, onChange }) {
  const source = baseToolboxSourceValue(recipe.baseToolbox?.source);
  const entry = toolboxCatalog.find((item) => item.name === recipe.baseToolbox?.catalogEntry);
  const builtByThisRecipe =
    entry?.sourceBuild &&
    buildHistory.some((build) => build.id === entry.sourceBuild && build.recipe === recipe.name);
  return (
    <Card className="space-y-3 p-4">
      <h4 className="text-xs font-semibold uppercase text-muted-foreground">Base toolbox</h4>
      <Field label="Source">
        <Select value={source} onValueChange={(value) => onChange(value)}>
          <SelectTrigger>
            <SelectValue />
          </SelectTrigger>
          <SelectContent>
            <SelectItem value="builtin">Built-in toolbox (default)</SelectItem>
            <SelectItem value="catalog">Toolbox catalog entry</SelectItem>
            <SelectItem value="image">Another image</SelectItem>
            <SelectItem value="none">None: the Dockerfile has its own FROM</SelectItem>
          </SelectContent>
        </Select>
      </Field>
      {source === "catalog" && (
        <Field label="Catalog entry">
          <Select
            value={recipe.baseToolbox.catalogEntry || ""}
            onValueChange={(catalogEntry) => onChange("catalog", { catalogEntry })}
          >
            <SelectTrigger>
              <SelectValue placeholder="Select a toolbox" />
            </SelectTrigger>
            <SelectContent>
              {toolboxCatalog.map((item) => (
                <SelectItem key={item.name} value={item.name}>
                  {item.name} · {item.repository}:{item.tag}
                </SelectItem>
              ))}
            </SelectContent>
          </Select>
          {builtByThisRecipe && (
            <p className="text-xs text-amber-300">
              This recipe builds its own base. Each build will stack on the previous image.
            </p>
          )}
        </Field>
      )}
      {source === "image" && (
        <>
          <Field label="Image">
            <Input
              value={recipe.baseToolbox.image || ""}
              onChange={(event) =>
                onChange("image", {
                  ...recipe.baseToolbox,
                  image: event.target.value,
                })
              }
            />
          </Field>
          <Field label="Pull credential">
            <Select
              value={recipe.baseToolbox.pullCredential || "none"}
              onValueChange={(pullCredential) =>
                onChange("image", {
                  ...recipe.baseToolbox,
                  pullCredential: pullCredential === "none" ? "" : pullCredential,
                })
              }
            >
              <SelectTrigger>
                <SelectValue />
              </SelectTrigger>
              <SelectContent>
                <SelectItem value="none">None</SelectItem>
                {credentials.map((credential) => (
                  <SelectItem key={credential.id} value={credential.id}>
                    {credential.name}
                  </SelectItem>
                ))}
              </SelectContent>
            </Select>
          </Field>
        </>
      )}
    </Card>
  );
}
