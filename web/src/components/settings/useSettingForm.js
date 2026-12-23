import { useCallback, useEffect, useRef, useState } from "react";
import { sameSettingValue } from "./dirtyRegistry.js";

// useSettingForm holds one Settings card's editable value and the value last
// loaded or saved, so the card knows when it has unsaved edits and Cancel can
// go back (#1195). Each card keeps its own GET/PUT calls:
//   form.load(promiseOfValue)            after mount
//   form.save(async (value) => saved)    on Save; return the saved value,
//                                        or undefined to keep the edited one
//   form.commit(fn)                      a change already stored by an action
export function useSettingForm(initial) {
  const [value, setValue] = useState(initial);
  const [baseline, setBaseline] = useState(initial);
  const [loading, setLoading] = useState(true);
  const [saving, setSaving] = useState(false);
  const [error, setError] = useState("");
  const [saved, setSaved] = useState(false);
  const timer = useRef(null);
  useEffect(() => () => clearTimeout(timer.current), []);

  const reset = useCallback((next) => { setValue(next); setBaseline(next); }, []);
  const load = useCallback((promise) => {
    setLoading(true);
    return Promise.resolve(promise)
      .then((next) => { reset(next); setError(""); })
      .catch((err) => setError(`Failed to load: ${err.message}`))
      .finally(() => setLoading(false));
  }, [reset]);
  const update = useCallback((updater) => {
    setSaved(false);
    setValue((current) => (typeof updater === "function" ? updater(current) : updater));
  }, []);
  // commit applies a change that is already stored on the server (an
  // immediate action such as Remove) to both the edited and the saved value,
  // so other unsaved edits in the card stay unsaved.
  const commit = useCallback((fn) => { setValue(fn); setBaseline(fn); }, []);
  const cancel = useCallback(() => { setValue(baseline); setError(""); }, [baseline]);
  const save = useCallback(async (fn) => {
    setSaving(true);
    setError("");
    try {
      const result = await fn(value);
      reset(result === undefined ? value : result);
      setSaved(true);
      clearTimeout(timer.current);
      timer.current = setTimeout(() => setSaved(false), 2500);
      return true;
    } catch (err) {
      setError(err.message);
      return false;
    } finally {
      setSaving(false);
    }
  }, [value, reset]);

  return {
    value, update, reset, commit, load, save, cancel, setError,
    loading, saving, saved, error,
    dirty: !loading && !sameSettingValue(value, baseline),
  };
}
