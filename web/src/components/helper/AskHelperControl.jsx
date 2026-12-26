import React, { useEffect, useRef, useState } from "react";
import { api } from "../../lib/api";
import { buildHelperPlaceValues } from "../../lib/helper/context.js";
import { AskHelperPanel, HelperPanelBoundary } from "./AskHelperPanel.jsx";
import { Button } from "../ui/button";

export function AskHelperControl({ placeID, values, conversationKey = "page", label = "Ask helper", isAdmin = false, onCreateHelper, onOptionalToggle, insideDialog = false, panelOpen = false, onPanelOpenChange }) {
  const [availability, setAvailability] = useState(null);
  const [pageOpen, setPageOpen] = useState(false);
  // Inside a dialog the dialog owns the state: its Escape handler closes the
  // panel wherever the focus is.
  const open = insideDialog ? panelOpen : pageOpen;
  const buttonRef = useRef(null);
  const setPanelOpen = (next) => { setPageOpen(next); onPanelOpenChange?.(next); };
  useEffect(() => {
    let active = true;
    api.getHelper().then((result) => { if (active) setAvailability(result); }).catch(() => { if (active) setAvailability(null); });
    return () => { active = false; };
  }, []);
  useEffect(() => {
    if (!open) return undefined;
    if (!insideDialog) document.body.classList.add("ask-helper-panel-open");
    return () => { if (!insideDialog) document.body.classList.remove("ask-helper-panel-open"); };
  }, [insideDialog, open]);
  if (!availability || (!availability.available && availability.reason === "not_configured" && !isAdmin)) return null;
  return <>
    <Button ref={buttonRef} variant="secondary" size="sm" onClick={() => setPanelOpen(true)}>{label}</Button>
    {open && <div className={insideDialog ? "absolute inset-0 z-[60] bg-card lg:inset-y-0 lg:left-auto lg:right-0 lg:w-[380px] lg:border-l lg:border-border" : "fixed inset-0 z-[60] bg-card lg:inset-y-0 lg:left-auto lg:right-0 lg:w-[25rem] lg:border-l lg:border-border"}>
      <HelperPanelBoundary onClose={() => setPanelOpen(false)}>
        <AskHelperPanel placeID={placeID} values={buildHelperPlaceValues(placeID, values)} availability={availability} conversationKey={`${insideDialog ? "dialog" : "page"}-${conversationKey}`} onClose={() => setPanelOpen(false)} returnFocusRef={buttonRef} onCreateHelper={onCreateHelper} onOptionalToggle={onOptionalToggle} insideDialog={insideDialog} className="flex h-full min-h-0 w-full flex-col bg-background" />
      </HelperPanelBoundary>
    </div>}
  </>;
}
