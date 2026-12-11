import React, { useEffect, useRef, useState } from "react";
import { Search, ChevronDown, ChevronUp } from "lucide-react";
import { cn } from "../lib/utils";
import { AGENT_TYPE_ICON } from "../lib/agentTypes.js";
import { builtInTiles, customAgents, searchAgents, lockedTile } from "../lib/agentPicker.js";

// Renders the icon (SVG data URI) or monogram fallback for a tile entry.
// Looks up the lucide icon by agentType (e.g. "opencode"), not by monogram.
function AgentIcon({ icon, monogram, agentType }) {
  if (typeof icon === "string") {
    return <img alt="" className="h-6 w-6" src={`data:image/svg+xml;base64,${btoa(unescape(encodeURIComponent(icon)))}`} />;
  }
  const IconComponent = icon || AGENT_TYPE_ICON[agentType];
  if (IconComponent) {
    return React.createElement(IconComponent, { "aria-hidden": true, className: "h-5 w-5" });
  }
  if (monogram) {
    return (
      <span aria-hidden="true" className="grid h-6 w-6 place-items-center rounded bg-muted text-[10px]">
        {monogram}
      </span>
    );
  }
  return null;
}

// Single tile button used for built-in agents and the "More" tile.
// When `buttonRef` is passed, the button forwards it so the parent can
// focus it (e.g. after closing the pop-up).
function AgentTile({ tile, selected, disabled, onClick, label, suffix, buttonRef, ...rest }) {
  return (
    <button
      ref={buttonRef}
      type="button"
      aria-pressed={selected}
      disabled={disabled && !selected}
      onClick={() => !disabled && onClick?.()}
      className={cn(
        "rounded-lg border px-3 py-2.5 text-left transition-colors focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-accent/50 disabled:opacity-50",
        selected ? "border-accent bg-accent/10" : "border-border hover:bg-muted/40",
        disabled && "cursor-default"
      )}
      {...rest}
    >
      <span className="mb-1 flex items-center gap-2 text-[13px] font-semibold text-foreground">
        {tile && <AgentIcon icon={tile.icon} monogram={tile.hiveLabel} agentType={tile.agentType} />}
        {label}
        {suffix}
      </span>
      {tile?.summary && <span className="block text-[11.5px] text-muted-foreground">{tile.summary}</span>}
      {tile?.hint && <span className="mt-1 block text-[11px] text-muted-foreground">{tile.hint}</span>}
    </button>
  );
}

// Pop-up panel for custom agents with search and keyboard navigation.
// Rendered absolutely positioned outside the grid cell.
function CustomAgentPopup({ agents, value, onSelect, onClose }) {
  const [query, setQuery] = useState("");
  const [highlighted, setHighlighted] = useState(-1);
  const inputRef = useRef(null);
  const popupRef = useRef(null);
  const filtered = searchAgents(agents, query);

  useEffect(() => {
    popupRef.current?.scrollIntoView({ block: "nearest" });
    inputRef.current?.focus();
  }, []);

  useEffect(() => {
    setHighlighted(-1);
  }, [query]);

  const moveHighlight = (direction) => {
    setHighlighted((prev) => {
      if (filtered.length === 0) return -1;
      if (prev === -1) return 0;
      const next = prev + direction;
      return next < 0 ? filtered.length - 1 : next >= filtered.length ? 0 : next;
    });
  };

  const handleKeyDown = (e) => {
    switch (e.key) {
      case "ArrowDown":
        e.preventDefault();
        moveHighlight(1);
        break;
      case "ArrowUp":
        e.preventDefault();
        moveHighlight(-1);
        break;
      case "Enter":
        e.preventDefault();
        if (highlighted >= 0 && highlighted < filtered.length) {
          onSelect(filtered[highlighted].agentType);
        }
        break;
      case "Escape":
        e.preventDefault();
        onClose();
        break;
      default:
        break;
    }
  };

  const activeOptionId = highlighted >= 0 && highlighted < filtered.length
    ? `agent-option-${filtered[highlighted].agentType}`
    : undefined;

  return (
    <div
      ref={popupRef}
      className="z-50 mt-1 max-h-72 w-80 max-w-[90vw] overflow-auto rounded-lg border border-border bg-card shadow-lg"
      data-agent-picker-popup
      role="listbox"
      aria-label="Custom agents"
      onKeyDown={handleKeyDown}
    >
      <div className="sticky top-0 bg-card px-2 pt-2">
        <div className="relative">
          <Search className="absolute left-2 top-1.5 h-4 w-4 text-muted-foreground" />
          <input
            ref={inputRef}
            type="text"
            className="w-full rounded-md border border-border bg-background py-1.5 pl-8 pr-2 text-sm outline-none focus:border-accent"
            placeholder="Search agents"
            value={query}
            onChange={(e) => setQuery(e.target.value)}
            aria-activedescendant={activeOptionId}
          />
        </div>
      </div>
      <div className="max-h-52 overflow-y-auto p-1">
        {filtered.length === 0 && (
          <div className="px-3 py-2 text-sm text-muted-foreground">No agents found</div>
        )}
        {filtered.map((agent, idx) => {
          const isSelected = agent.agentType === value;
          const isHighlighted = idx === highlighted;
          return (
            <div
              key={agent.agentType}
              id={`agent-option-${agent.agentType}`}
              role="option"
              aria-selected={isSelected}
              className={cn(
                "flex cursor-pointer items-start gap-2 rounded-md px-2 py-1.5 text-sm",
                isHighlighted ? "bg-muted" : "",
                isSelected && !isHighlighted ? "bg-accent/10" : ""
              )}
              onClick={() => onSelect(agent.agentType)}
              onMouseEnter={() => setHighlighted(idx)}
            >
              <AgentIcon icon={agent.icon} monogram={agent.hiveLabel} agentType={agent.agentType} />
              <div className="min-w-0">
                <div className="font-semibold text-foreground">{agent.displayName}</div>
                {agent.summary && <div className="text-[11.5px] text-muted-foreground">{agent.summary}</div>}
                {agent.hint && <div className="mt-0.5 text-[11px] text-muted-foreground">{agent.hint}</div>}
              </div>
            </div>
          );
        })}
      </div>
    </div>
  );
}

export function AgentPicker({ definitions, mode, value, onChange, disabled }) {
  const builtIns = builtInTiles(definitions, mode);
  const customs = customAgents(definitions, mode);
  const [popupOpen, setPopupOpen] = useState(false);
  const moreButtonRef = useRef(null);
  const pickerContainerRef = useRef(null);

  // Close popup on outside click
  useEffect(() => {
    if (!popupOpen) return;
    const handler = (e) => {
      if (pickerContainerRef.current && !pickerContainerRef.current.contains(e.target)) {
        setPopupOpen(false);
      }
    };
    document.addEventListener("mousedown", handler);
    return () => document.removeEventListener("mousedown", handler);
  }, [popupOpen]);

  // Determine which custom agent is selected
  const selectedCustom = customs.find((c) => c.agentType === value);

  const handleMoreClick = () => {
    if (disabled) return;
    setPopupOpen((open) => !open);
  };

  const handleSelect = (agentType) => {
    onChange(agentType);
    setPopupOpen(false);
    // Return focus to the More tile after selection
    moreButtonRef.current?.focus();
  };

  const handleClose = () => {
    setPopupOpen(false);
    // Return focus to the More tile on close
    moreButtonRef.current?.focus();
  };

  // Edit mode: determine what to show in the locked "More" tile.
  // A custom agent whose definition is missing still gets a locked tile
  // showing the raw agent type (requirement 9).
  const isCustomAgent = (definitions || []).some(
    (d) => d.agentType === value && d.origin !== "built-in"
  );
  // In edit mode: if the value is not a built-in tile, it's either a
  // custom agent (existing or missing definition) or an unknown type.
  // Show a locked tile in either case.
  const isNotBuiltIn = !builtIns.some((t) => t.agentType === value);
  const lockedTileData = isNotBuiltIn ? lockedTile(definitions, value) : null;

  const hasCustoms = customs.length > 0;
  const showLockedMoreTile = disabled && (isCustomAgent || isNotBuiltIn || hasCustoms);

  return (
    <div className="relative" ref={pickerContainerRef}>
      <div className="grid gap-2" style={{ gridTemplateColumns: "repeat(auto-fill, minmax(150px, 1fr))" }}>
        {builtIns.map((tile) => (
          <AgentTile
            key={tile.agentType}
            tile={tile}
            selected={tile.agentType === value}
            disabled={disabled}
            onClick={() => onChange(tile.agentType)}
            label={tile.displayName}
          />
        ))}

        {hasCustoms && !disabled && (
          <div className="relative">
            <AgentTile
              buttonRef={moreButtonRef}
              tile={selectedCustom || null}
              selected={!!selectedCustom}
              disabled={disabled}
              onClick={handleMoreClick}
              label={selectedCustom ? selectedCustom.displayName : `More (${customs.length})`}
              suffix={
                <span className="ml-auto text-muted-foreground">
                  {popupOpen ? <ChevronUp className="h-4 w-4" /> : <ChevronDown className="h-4 w-4" />}
                </span>
              }
              aria-haspopup="listbox"
              aria-expanded={popupOpen}
            />
            {popupOpen && (
              <div className="absolute left-0 top-full z-50">
                <CustomAgentPopup
                  agents={customs}
                  value={value}
                  onSelect={handleSelect}
                  onClose={handleClose}
                />
              </div>
            )}
          </div>
        )}

        {showLockedMoreTile && (
          <AgentTile
            tile={lockedTileData}
            selected={true}
            disabled={true}
            label={lockedTileData?.displayName || value}
          />
        )}
      </div>
    </div>
  );
}
