import React, { useState } from "react";
import { Field } from "../ui/label";
import { Input } from "../ui/input";
import { Button } from "../ui/button";
import { Dialog, DialogBody, DialogContent, DialogFooter, DialogHeader } from "../ui/dialog";
import { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from "../ui/select";
import { validateRecipe } from "./recipeLogic.js";

const SEED_EXTEND = "extend-default-toolbox";
const SEED_FULL = "full-agent-tools";

export function NewRecipeDialog({ recipes, onClose, onCreate }) {
  const [source, setSource] = useState(SEED_EXTEND);
  const [name, setName] = useState("");
  const [repository, setRepository] = useState("");
  const [error, setError] = useState("");
  const [busy, setBusy] = useState(false);

  async function submit(event) {
    event.preventDefault();
    const invalid = validateRecipe(name, repository);
    if (invalid) return setError(invalid);
    setBusy(true);
    try {
      const data = { name, repository };
      if (source === "empty") {
        Object.assign(data, {
          description: "",
          dockerfile: "FROM alpine:3.24",
          baseToolbox: { source: "" },
        });
      } else if (source.startsWith("copy:")) {
        data.copyOf = source.slice(5);
      } else {
        data.seed = source;
      }
      await onCreate(data);
    } catch (err) {
      setError(err.message);
    } finally {
      setBusy(false);
    }
  }

  return (
    <Dialog open onOpenChange={(open) => !open && onClose()}>
      <DialogContent>
        <DialogHeader title="New recipe" />
        <form onSubmit={submit}>
          <DialogBody className="space-y-3">
            <Field label="Start from">
              <Select value={source} onValueChange={setSource}>
                <SelectTrigger>
                  <SelectValue />
                </SelectTrigger>
                <SelectContent>
                  <SelectItem value={SEED_EXTEND}>Extend the default toolbox</SelectItem>
                  <SelectItem value={SEED_FULL}>Full agent-tools Dockerfile</SelectItem>
                  {recipes.map((recipe) => (
                    <SelectItem key={recipe.name} value={`copy:${recipe.name}`}>
                      Copy {recipe.name}
                    </SelectItem>
                  ))}
                  <SelectItem value="empty">Empty Dockerfile</SelectItem>
                </SelectContent>
              </Select>
            </Field>
            <Field label="Name">
              <Input value={name} onChange={(event) => setName(event.target.value)} required />
            </Field>
            <Field label="Repository">
              <Input
                value={repository}
                onChange={(event) => setRepository(event.target.value)}
                required
              />
            </Field>
            {error && (
              <p role="alert" className="text-sm text-red-400">
                {error}
              </p>
            )}
          </DialogBody>
          <DialogFooter>
            <Button type="button" variant="secondary" onClick={onClose}>
              Cancel
            </Button>
            <Button disabled={busy}>{busy ? "Creating…" : "Create recipe"}</Button>
          </DialogFooter>
        </form>
      </DialogContent>
    </Dialog>
  );
}
