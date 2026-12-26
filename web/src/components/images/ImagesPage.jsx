import React, { useEffect, useRef, useState } from "react";
import { api } from "../../lib/api";
import { Card } from "../ui/card";
import { Button } from "../ui/button";
import { PageHeader } from "../ui/PageHeader";
import { Table, Thead, Th, Tbody, Tr, Td } from "../ui/table";
import { BuildTargetTab } from "./BuildTargetTab";
import { NewRecipeDialog } from "./NewRecipeDialog";
import { RecipeEditor } from "./RecipeEditor";
import { BuildDialog } from "./BuildDialog";
import { BuildsTab } from "./BuildsTab";
import { BuildPage } from "./BuildPage";
import { AddToolboxDialog } from "./AddToolboxDialog";
import { mergeToolboxCatalogEntry } from "./buildLogic.js";
import { AskHelperPanel, HelperPanelBoundary } from "../helper/AskHelperPanel.jsx";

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

export function ImagesPage({ onNavigate, buildId }) {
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
  const [building, setBuilding] = useState(null);
  const [addBuild, setAddBuild] = useState(null);
  const [conflictBuild, setConflictBuild] = useState(null);
  const [failingLine, setFailingLine] = useState(null);
  const [helperAvailability, setHelperAvailability] = useState(null);
  const [helperOpen, setHelperOpen] = useState(false);
  const [helperValues, setHelperValues] = useState(null);
  const helperButtonRef = useRef(null);
  async function openHelper() {
    try {
      const current = await api.getHelper();
      setHelperAvailability(current);
      if (current.available || current.reason === "helper_stopped") setHelperOpen(true);
    } catch { setHelperAvailability(null); }
  }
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
  useEffect(() => { api.getHelper().then(setHelperAvailability).catch(() => setHelperAvailability(null)); }, []);
  useEffect(() => {
    if (!buildHistory.some((build) => build.status === "Pending" || build.status === "Running")) return undefined;
    const timer = setInterval(() => api.listImageBuilds().then(setBuildHistory).catch(() => {}), 5000);
    return () => clearInterval(timer);
  }, [buildHistory]);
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
  async function startBuild(recipe, tag) {
    const build = await api.startImageBuild(recipe.name, { tag });
    setBuildHistory((current) => [build, ...current]);
    onNavigate({ type: "image-build", id: build.id });
    return build;
  }
  async function saveToolboxCatalog(entry) {
    const latest = await api.getHarnessToolImages();
    const rows = mergeToolboxCatalogEntry(latest || [], entry);
    if (rows === latest) {
      setToolboxCatalog(latest || []);
      return;
    }
    const saved = await api.setHarnessToolImages(rows);
    setToolboxCatalog(saved || rows);
  }

  if (buildId) {
    return <>
      <BuildPage
        id={buildId}
        onBack={() => { setTab("Builds"); onNavigate({ type: "images" }); }}
        onBuildAgain={async (recipeName) => { const recipe = await api.getImageRecipe(recipeName); setBuilding(recipe); onNavigate({ type: "images" }); }}
        onOpenRecipe={async (recipeName, line) => { const recipe = await api.getImageRecipe(recipeName); setFailingLine(line || null); setSelected(recipe); onNavigate({ type: "images" }); }}
        onAddToCatalog={setAddBuild}
      />
      {addBuild && <AddToolboxDialog build={addBuild} images={toolboxCatalog} onClose={() => setAddBuild(null)} onSave={saveToolboxCatalog} />}
    </>;
  }
  return (
    <div className={helperOpen ? "flex flex-col gap-4 lg:flex-row" : "space-y-4"}>
    <div className={helperOpen ? "min-w-0 flex-1 space-y-4" : "space-y-4"}>
      <PageHeader title="Images" subtitle="Build your own images in the cluster, for example a toolbox with extra tools, and push them to your registry." />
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
        <BuildsTab builds={buildHistory} catalog={toolboxCatalog} onAddToCatalog={setAddBuild} onOpen={(build) => onNavigate({ type: "image-build", id: build.id })} />
      ) : selected ? (
        <>
        {helperAvailability && (helperAvailability.available || helperAvailability.reason === "helper_stopped") && <div className="flex justify-end"><Button ref={helperButtonRef} variant="secondary" onClick={() => void openHelper()}>Ask helper</Button></div>}
        <RecipeEditor
          recipe={selected}
          target={target}
          credentials={credentials}
          toolboxCatalog={toolboxCatalog}
          buildHistory={buildHistory}
          onBack={() => setSelected(null)}
          onSave={saveRecipe}
          onBuild={setBuilding}
          onDraftChange={setHelperValues}
          failingLine={failingLine}
          onReload={async () => {
            const latest = await api.getImageRecipe(selected.name);
            setSelected(latest);
          }}
        />
        </>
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
            <Table><Thead><Tr><Th>Recipe</Th><Th>Origin</Th><Th>Pushes to</Th><Th /></Tr></Thead><Tbody>
                {recipes.map((r) => (
                  <Tr key={r.name}>
                    <Td>
                      <button
                        className="font-medium hover:text-accent"
                        onClick={() => setSelected(r)}
                      >
                        {r.name}
                      </button>
                      <div className="text-xs text-muted-foreground">{r.description}</div>
                    </Td>
                    <Td className="text-muted-foreground">
                      {r.builtIn ? (r.edited ? "Edited built-in" : "Built-in") : "Custom"}
                    </Td>
                    <Td className="font-mono text-xs">
                      {target.registry
                        ? `${target.registry.replace(/\/$/, "")}/${r.repository}`
                        : "Build target not set"}
                    </Td>
                    <Td className="text-right">
                      <Button variant="secondary" size="sm" disabled={!target.registry} onClick={() => setBuilding(r)}>
                        Build
                      </Button>
                    </Td>
                  </Tr>
                ))}
              </Tbody></Table>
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
      {building && <BuildDialog
        recipe={building}
        target={target}
        onClose={() => setBuilding(null)}
        onStart={startBuild}
        onNoTarget={() => { setBuilding(null); setTab("Build target"); }}
        onBuildConflict={async () => {
          const builds = await api.listImageBuilds();
          setBuildHistory(builds);
          setConflictBuild(builds.find((build) => build.recipe === building.name && ["Pending", "Running"].includes(build.status)) || null);
        }}
      />}
      {conflictBuild && <Card role="alert" className="fixed bottom-4 right-4 z-40 max-w-md p-4 shadow-lg">
        <p className="text-sm">A build of this recipe is already running. <button className="underline" onClick={() => { onNavigate({ type: "image-build", id: conflictBuild.id }); setConflictBuild(null); }}>Open that build</button></p>
        <Button variant="ghost" size="sm" onClick={() => setConflictBuild(null)}>Dismiss</Button>
      </Card>}
      {addBuild && <AddToolboxDialog build={addBuild} images={toolboxCatalog} onClose={() => setAddBuild(null)} onSave={saveToolboxCatalog} />}
    </div>
    {helperOpen && helperAvailability && selected && <HelperPanelBoundary key="images-recipe-helper" onClose={() => setHelperOpen(false)}><AskHelperPanel key={`recipe-helper-${selected.name}`} placeID="images/recipe-editor" conversationKey={`image-recipe-${selected.name}`} values={helperValues || { recipeName: selected.name, dockerfile: selected.dockerfile || "" }} availability={helperAvailability} onClose={() => setHelperOpen(false)} returnFocusRef={helperButtonRef} /></HelperPanelBoundary>}
    </div>
  );
}
