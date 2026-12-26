import React, { useEffect, useState } from "react";
import { ArrowLeft, Save, RotateCcw } from "lucide-react";
import { api } from "../../lib/api";
import { Card } from "../ui/card";
import { Input } from "../ui/input";
import { Field } from "../ui/label";
import { Button } from "../ui/button";
import { changedLines, baseToolboxPayload, validateRecipe } from "./recipeLogic.js";
import { DockerfileEditor } from "./DockerfileEditor";
import { BaseToolboxPanel } from "./BaseToolboxPanel";

function errorMessage(error) {
  if (error.status === 409)
    return "This recipe changed elsewhere. Reload the saved recipe before editing again.";
  return error.message;
}

export function RecipeEditor({
  recipe: original,
  target,
  credentials,
  toolboxCatalog,
  buildHistory,
  onBack,
  onSave,
  onReload,
  onBuild,
  onDraftChange,
  failingLine,
}) {
  const [recipe, setRecipe] = useState(original);
  const [savedRecipe, setSavedRecipe] = useState(original);
  const [error, setError] = useState("");
  const [busy, setBusy] = useState(false);

  useEffect(() => {
    const initial =
      original.name === "full-agent-tools"
        ? { ...original, baseToolbox: { source: "" } }
        : original;
    setRecipe(initial);
    setSavedRecipe(initial);
  }, [original]);

  useEffect(() => { onDraftChange?.({ recipeName: recipe.name, dockerfile: recipe.dockerfile || "" }); }, [onDraftChange, recipe.name, recipe.dockerfile]);

  const changed = changedLines(savedRecipe.dockerfile || "", recipe.dockerfile || "");

  async function save() {
    const invalid = validateRecipe(recipe.name, recipe.repository);
    if (invalid) return setError(invalid);
    setBusy(true);
    setError("");
    try {
      const saved = await onSave({
        ...recipe,
        baseToolbox: recipe.baseToolbox || { source: "" },
      });
      setSavedRecipe(saved || recipe);
      setRecipe(saved || recipe);
    } catch (saveError) {
      setError(errorMessage(saveError));
    } finally {
      setBusy(false);
    }
  }

  async function reset() {
    setBusy(true);
    setError("");
    try {
      const resetRecipe = await api.resetImageRecipe(recipe.name);
      setRecipe(resetRecipe);
      setSavedRecipe(resetRecipe);
    } catch (resetError) {
      setError(errorMessage(resetError));
    } finally {
      setBusy(false);
    }
  }

  function updateBase(source, values) {
    setRecipe((current) => ({
      ...current,
      baseToolbox: baseToolboxPayload(source, values),
    }));
  }

  return (
    <div>
      <div className="mb-4 flex flex-wrap items-center gap-3">
        <Button variant="ghost" size="sm" onClick={onBack}>
          <ArrowLeft className="h-4 w-4" />
          Recipes
        </Button>
        <h3 className="text-lg font-semibold">{recipe.name}</h3>
        {recipe.edited && (
          <span className="rounded border border-amber-400/50 px-2 py-1 text-xs text-amber-300">
            Edited
          </span>
        )}
        <div className="ml-auto flex flex-wrap justify-end gap-2">
          <Button
            variant="secondary"
            disabled={busy}
            onClick={() => {
              setRecipe(savedRecipe);
              setError("");
            }}
          >
            Discard
          </Button>
          {recipe.builtIn && recipe.edited && (
            <Button variant="secondary" disabled={busy} onClick={reset}>
              <RotateCcw className="h-4 w-4" />
              Reset to default
            </Button>
          )}
          <Button disabled={busy} onClick={save}>
            <Save className="h-4 w-4" />
            Save
          </Button>
          <Button disabled={busy || !target.registry} onClick={async () => {
            const invalid = validateRecipe(recipe.name, recipe.repository);
            if (invalid) return setError(invalid);
            setBusy(true);
            setError("");
            try {
              const saved = await onSave({ ...recipe, baseToolbox: recipe.baseToolbox || { source: "" } });
              setRecipe(saved || recipe);
              setSavedRecipe(saved || recipe);
              onBuild(saved || recipe);
            } catch (saveError) { setError(errorMessage(saveError)); }
            finally { setBusy(false); }
          }}>Save and build</Button>
        </div>
      </div>
      <p className="mb-4 text-sm text-muted-foreground">{recipe.description}</p>
      <div className="grid gap-4 lg:grid-cols-[minmax(0,2fr)_minmax(280px,1fr)]">
        <section>
          <DockerfileEditor
            saved={savedRecipe.dockerfile || ""}
            value={recipe.dockerfile || ""}
            failingLine={failingLine}
            changed={changed}
            onChange={(dockerfile) => setRecipe((current) => ({ ...current, dockerfile }))}
          />
          <p className="mt-2 text-xs text-muted-foreground">
            Changed lines are marked in green. Dockerfile syntax is checked on save; a build is the
            real test.
          </p>
        </section>
        <aside className="space-y-3">
          <Card className="space-y-3 p-4">
            <h4 className="text-xs font-semibold uppercase text-muted-foreground">Recipe</h4>
            <Field label="Description">
              <Input
                value={recipe.description || ""}
                onChange={(event) => setRecipe({ ...recipe, description: event.target.value })}
              />
            </Field>
            <Field label="Repository">
              <Input
                value={recipe.repository}
                onChange={(event) => setRecipe({ ...recipe, repository: event.target.value })}
              />
              <p className="mt-1 font-mono text-[11px] text-muted-foreground">
                {target.registry
                  ? `${target.registry.replace(/\/$/, "")}/${recipe.repository}`
                  : "Build target not set"}
              </p>
            </Field>
          </Card>
          <BaseToolboxPanel
            recipe={recipe}
            toolboxCatalog={toolboxCatalog}
            credentials={credentials}
            buildHistory={buildHistory}
            onChange={updateBase}
          />
          <Card className="p-4">
            <h4 className="mb-2 text-xs font-semibold uppercase text-muted-foreground">
              Toolbox layout
            </h4>
            <p className="text-xs text-muted-foreground">
              A toolbox is copied into the agent pod. Put Alpine packages under{" "}
              <code>/opt/agent-tools-root</code> using{" "}
              <code>apk add --root /opt/agent-tools-root</code>, and static binaries under{" "}
              <code>/opt/agent-tools/bin</code>; a plain <code>RUN apk add</code> will not reach the
              agent. Builds target the nodes’ architecture.
            </p>
          </Card>
        </aside>
      </div>
      {error && (
        <p role="alert" className="mt-3 text-sm text-red-400">
          {error}
          {error.includes("changed elsewhere") && (
            <button className="ml-2 underline" onClick={onReload}>
              Reload recipe
            </button>
          )}
        </p>
      )}
    </div>
  );
}
