import React, { useEffect, useRef, useState } from "react";
import { CircleHelp } from "lucide-react";
import { buildHelperPlaceValues } from "../../lib/helper/context.js";
import { AskHelperPanel, HelperPanelBoundary } from "./AskHelperPanel.jsx";
import { helperCanBeOpened, useHelperAvailability } from "./useHelperAvailability.js";
import { Button } from "../ui/button";

export function AskHelperControl({ placeID, values, conversationKey = "page", label = "Ask helper", isAdmin = false, onCreateHelper, onOptionalToggle, onLoadContext, insideDialog = false, panelOpen = false, onPanelOpenChange, compact = false, suggestedQuestions }) {
  const { availability } = useHelperAvailability();
  const [pageOpen, setPageOpen] = useState(false);
  const [loadedValues, setLoadedValues] = useState({});
  const loadContextSequence = useRef(0);
  // Inside a dialog the dialog owns the state: its Escape handler closes the
  // panel wherever the focus is.
  const open = insideDialog ? panelOpen : pageOpen;
  const buttonRef = useRef(null);
  const setPanelOpen = (next) => {
    setPageOpen(next);
    onPanelOpenChange?.(next);
    const sequence = ++loadContextSequence.current;
    if (!next) { setLoadedValues({}); return; }
    if (onLoadContext) {
      setLoadedValues({});
      Promise.resolve().then(onLoadContext).then((nextValues) => {
        if (sequence === loadContextSequence.current) setLoadedValues(nextValues || {});
      }).catch(() => {
        if (sequence === loadContextSequence.current) setLoadedValues({});
      });
    }
  };
  useEffect(() => {
    if (!open) return undefined;
    if (!insideDialog) document.body.classList.add("ask-helper-panel-open");
    return () => { if (!insideDialog) document.body.classList.remove("ask-helper-panel-open"); };
  }, [insideDialog, open]);
  if (!helperCanBeOpened(availability, isAdmin)) return null;
  return <>
    <Button ref={buttonRef} className={`${open && insideDialog ? "relative z-[70] " : ""}${compact ? "shrink-0" : ""}`} variant="secondary" size="sm" aria-label={compact ? (open && insideDialog ? "Hide helper" : label) : undefined} title={compact ? (open && insideDialog ? "Hide helper" : label) : undefined} aria-expanded={open} onClick={() => setPanelOpen(!open)}>
      {compact && <CircleHelp className="h-4 w-4" aria-hidden="true" />}
      <span className={compact ? "agent-helper-label hidden md:inline" : undefined}>{open && insideDialog ? "Hide helper" : label}</span>
    </Button>
    {open && <div className={insideDialog ? "absolute inset-0 z-[60] bg-card lg:inset-y-0 lg:left-auto lg:right-0 lg:w-[380px] lg:border-l lg:border-border" : "fixed inset-0 z-[60] bg-card lg:inset-y-0 lg:left-auto lg:right-0 lg:w-[25rem] lg:border-l lg:border-border"}>
      <HelperPanelBoundary onClose={() => setPanelOpen(false)}>
        <AskHelperPanel placeID={placeID} values={buildHelperPlaceValues(placeID, { ...values, ...loadedValues })} availability={availability} conversationKey={`${insideDialog ? "dialog" : "page"}-${conversationKey}`} onClose={() => setPanelOpen(false)} returnFocusRef={buttonRef} onCreateHelper={onCreateHelper} onOptionalToggle={onOptionalToggle} suggestedQuestions={suggestedQuestions} insideDialog={insideDialog} className="flex h-full min-h-0 w-full flex-col bg-background" />
      </HelperPanelBoundary>
    </div>}
  </>;
}
