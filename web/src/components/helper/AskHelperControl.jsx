import React, { useEffect, useRef, useState } from "react";
import { buildHelperPlaceValues } from "../../lib/helper/context.js";
import { AskHelperPanel, HelperPanelBoundary } from "./AskHelperPanel.jsx";
import { helperCanBeOpened, useHelperAvailability } from "./useHelperAvailability.js";
import { Button } from "../ui/button";

export function AskHelperControl({ placeID, values, conversationKey = "page", label = "Ask helper", isAdmin = false, onCreateHelper, onOptionalToggle, insideDialog = false, panelOpen = false, onPanelOpenChange }) {
  const { availability } = useHelperAvailability();
  const [pageOpen, setPageOpen] = useState(false);
  // Inside a dialog the dialog owns the state: its Escape handler closes the
  // panel wherever the focus is.
  const open = insideDialog ? panelOpen : pageOpen;
  const buttonRef = useRef(null);
  const setPanelOpen = (next) => { setPageOpen(next); onPanelOpenChange?.(next); };
  useEffect(() => {
    if (!open) return undefined;
    if (!insideDialog) document.body.classList.add("ask-helper-panel-open");
    return () => { if (!insideDialog) document.body.classList.remove("ask-helper-panel-open"); };
  }, [insideDialog, open]);
  if (!helperCanBeOpened(availability, isAdmin)) return null;
  return <>
    <Button ref={buttonRef} className={open && insideDialog ? "relative z-[70]" : undefined} variant="secondary" size="sm" aria-expanded={open} onClick={() => setPanelOpen(!open)}>{open && insideDialog ? "Hide helper" : label}</Button>
    {open && <div className={insideDialog ? "absolute inset-0 z-[60] bg-card lg:inset-y-0 lg:left-auto lg:right-0 lg:w-[380px] lg:border-l lg:border-border" : "fixed inset-0 z-[60] bg-card lg:inset-y-0 lg:left-auto lg:right-0 lg:w-[25rem] lg:border-l lg:border-border"}>
      <HelperPanelBoundary onClose={() => setPanelOpen(false)}>
        <AskHelperPanel placeID={placeID} values={buildHelperPlaceValues(placeID, values)} availability={availability} conversationKey={`${insideDialog ? "dialog" : "page"}-${conversationKey}`} onClose={() => setPanelOpen(false)} returnFocusRef={buttonRef} onCreateHelper={onCreateHelper} onOptionalToggle={onOptionalToggle} insideDialog={insideDialog} className="flex h-full min-h-0 w-full flex-col bg-background" />
      </HelperPanelBoundary>
    </div>}
  </>;
}
