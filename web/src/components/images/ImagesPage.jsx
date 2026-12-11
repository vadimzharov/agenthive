import React, { useEffect, useState } from "react";
import { Image as ImageIcon } from "lucide-react";
import { api } from "../../lib/api";
import { Card } from "../ui/card";
import { Button } from "../ui/button";
import { BuildTargetTab } from "./BuildTargetTab";
import { NewRecipeDialog } from "./NewRecipeDialog";
import { RecipeEditor } from "./RecipeEditor";

function Tabs({ tab, setTab }) {
  return (
    <div className="flex gap-6 border-b border-border mb-5" role="tablist">
      {["Recipes", "Builds", "Build target"].map((label) => (
        <button
          key={label}
          role="tab"
          aria-selected={tab === label}
          onClick={() => setTab(label)}
          className={`pb-2 text-sm ${
            tab === label ? "border-b-2 border-accent text-foreground" : "text-muted-foreground"
          }`}
        >
          {label}
        </button>
      ))}
    </div>
  );
}

export function ImagesPage({ onNavigate }) {
  const [tab, setTab] = useState("Recipes");
  const [recipes, setRecipes] = useState([]);
  const [target, setTarget] = useState({
    registry: "",
    credential: "",
    architecture: "",
  });
  const [credentials, setCredentials] = useState([]);
  const [toolboxCatalog, setToolboxCatalog] = useState([]);
  const [buildHistory, setBuildHistory] = useState([]);
  const [loading, setLoading] = useState(true);
  const [error, setError] = useState("");
  const [notice, setNotice] = useState("");
  const [selected, setSelected] = useState(null);
  const [newOpen, setNewOpen] = useState(false);
  const refresh = async () => {
    setLoading(true);
    setError("");
    try {
      const [r, t, c, catalog, builds] = await Promise.all([
        api.listImageRecipes(),
        api.getImageBuildTarget(),
        api.listCredentials(),
        api.getHarnessToolImages(),
        api.listImageBuilds(),
      ]);
      setRecipes(r || []);
      setTarget({
        registry: t.registry || "",
        credential: t.credential || "",
        architecture: t.architecture || "",
      });
      setCredentials((c || []).filter((item) => item.kind === "registry"));
      setToolboxCatalog(catalog || []);
      setBuildHistory(builds || []);
    } catch (e) {
      setError(e.message);
    } finally {
      setLoading(false);
    }
  };
  useEffect(() => {
    refresh();
  }, []);
  async function saveRecipe(recipe) {
    const saved = await api.updateImageRecipe(recipe.name, recipe);
    setRecipes(await api.listImageRecipes());
    setSelected(saved);
    setNotice("Recipe saved.");
    return saved;
  }
  async function createRecipe(data) {
    const created = await api.createImageRecipe(data);
    setRecipes(await api.listImageRecipes());
    setNewOpen(false);
    setSelected(created);
  }
  return (
    <div className="max-w-6xl mx-auto space-y-4">
      <header>
        <div className="flex items-center gap-2">
          <ImageIcon className="h-5 w-5 text-accent" />
          <h2 className="text-lg font-semibold">Images</h2>
        </div>
        <p className="text-sm text-muted-foreground mt-1">
          Build your own images in the cluster, for example a toolbox with extra tools, and push
          them to your registry.
        </p>
      </header>
      <Tabs
        tab={tab}
        setTab={(next) => {
          setSelected(null);
          setTab(next);
          setNotice("");
        }}
      />
      {error && (
        <p role="alert" className="text-sm text-red-400">
          {error}
        </p>
      )}
      {notice && (
        <p role="status" className="text-sm text-emerald-400">
          {notice}
        </p>
      )}
      {loading ? (
        <p className="text-sm text-muted-foreground">Loading image settings…</p>
      ) : tab === "Build target" ? (
        <BuildTargetTab
          target={target}
          setTarget={setTarget}
          credentials={credentials}
          onSaved={(v) => {
            setTarget(v);
            setNotice("Build target saved.");
          }}
          onNavigate={onNavigate}
        />
      ) : tab === "Builds" ? (
        <Card className="p-6 text-sm text-muted-foreground">Build history will appear here.</Card>
      ) : selected ? (
        <RecipeEditor
          recipe={selected}
          target={target}
          credentials={credentials}
          toolboxCatalog={toolboxCatalog}
          buildHistory={buildHistory}
          onBack={() => setSelected(null)}
          onSave={saveRecipe}
          onReload={async () => {
            const latest = await api.getImageRecipe(selected.name);
            setSelected(latest);
          }}
        />
      ) : (
        <>
          {!target.registry && (
            <Card className="p-4 border-amber-500/40 bg-amber-500/5">
              <p className="text-sm">
                Set a build target before building recipes.{" "}
                <button className="text-accent underline" onClick={() => setTab("Build target")}>
                  Configure build target
                </button>
              </p>
            </Card>
          )}
          <div className="flex justify-end">
            <Button onClick={() => setNewOpen(true)}>New recipe</Button>
          </div>
          <Card className="overflow-hidden">
            <table className="w-full text-sm">
              <thead className="bg-muted/40 text-left">
                <tr>
                  <th className="p-3">Recipe</th>
                  <th className="p-3">Origin</th>
                  <th className="p-3">Pushes to</th>
                  <th className="p-3"></th>
                </tr>
              </thead>
              <tbody>
                {recipes.map((r) => (
                  <tr key={r.name} className="border-t border-border">
                    <td className="p-3">
                      <button
                        className="font-medium hover:text-accent"
                        onClick={() => setSelected(r)}
                      >
                        {r.name}
                      </button>
                      <div className="text-xs text-muted-foreground">{r.description}</div>
                    </td>
                    <td className="p-3 text-muted-foreground">
                      {r.builtIn ? (r.edited ? "Edited built-in" : "Built-in") : "Custom"}
                    </td>
                    <td className="p-3 font-mono text-xs">
                      {target.registry
                        ? `${target.registry.replace(/\/$/, "")}/${r.repository}`
                        : "Build target not set"}
                    </td>
                    <td className="p-3 text-right">
                      <Button variant="secondary" size="sm" disabled title="available soon">
                        Build
                      </Button>
                    </td>
                  </tr>
                ))}
              </tbody>
            </table>
            {!recipes.length && (
              <p className="p-4 text-sm text-muted-foreground">No recipes found.</p>
            )}
          </Card>
          {newOpen && (
            <NewRecipeDialog
              recipes={recipes}
              onClose={() => setNewOpen(false)}
              onCreate={createRecipe}
            />
          )}
        </>
      )}
    </div>
  );
}
