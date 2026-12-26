import React, { useEffect, useState } from "react";
import { api } from "../../lib/api";
import { buildHelperPlaceValues } from "../../lib/helper/context.js";
import { AskHelperPanel, HelperPanelBoundary } from "./AskHelperPanel.jsx";
import { Button } from "../ui/button";

export function AskHelperControl({ placeID, values, conversationKey = "page", label = "Ask helper", isAdmin = false, onCreateHelper, onOptionalToggle }) {
  const [availability, setAvailability] = useState(null);
  const [open, setOpen] = useState(false);
  useEffect(() => {
    let active = true;
    api.getHelper().then((result) => { if (active) setAvailability(result); }).catch(() => { if (active) setAvailability(null); });
    return () => { active = false; };
  }, []);
  useEffect(() => {
    if (!open) return undefined;
    document.body.classList.add("ask-helper-panel-open");
    return () => document.body.classList.remove("ask-helper-panel-open");
  }, [open]);
  if (!availability || (!availability.available && availability.reason === "not_configured" && !isAdmin)) return null;
  return <>
    <Button variant="secondary" size="sm" onClick={() => setOpen(true)}>{label}</Button>
    {open && <div className="fixed inset-0 z-[60] bg-card lg:inset-y-0 lg:left-auto lg:right-0 lg:w-[25rem] lg:border-l lg:border-border">
      <HelperPanelBoundary onClose={() => setOpen(false)}>
        <AskHelperPanel placeID={placeID} values={buildHelperPlaceValues(placeID, values)} availability={availability} conversationKey={`page-${conversationKey}`} onClose={() => setOpen(false)} onCreateHelper={onCreateHelper} onOptionalToggle={onOptionalToggle} className="flex h-full min-h-0 w-full flex-col bg-background" />
      </HelperPanelBoundary>
    </div>}
  </>;
}
