import React from "react";
import { describe, expect, it } from "vitest";
import { render, screen } from "@testing-library/react";
import { HandoffPanel, handoffStateText } from "./HandoffPanel";

describe("HandoffPanel", () => {
  it.each([
    ["pending", "Handoff pending while the task is queued or running."],
    ["submitted", "Handoff submitted."],
    ["missing", "No handoff: the agent finished without writing one"],
    ["invalid", "Handoff is invalid."],
    ["disabled", "Handoff disabled for this task."],
  ])("describes the %s state", (state, expected) => {
    expect(handoffStateText({ state })).toBe(expected);
  });

  it("does not link unsafe artifact schemes", () => {
    render(<HandoffPanel handoff={{ state: "submitted", outcome: "completed", artifacts: ["javascript:alert(1)"] }} />);
    expect(screen.queryByRole("link")).toBeNull();
    expect(screen.getByText("javascript:alert(1)")).toBeTruthy();
  });

  it("renders body as sanitized Markdown text", () => {
    render(<HandoffPanel handoff={{ state: "submitted", outcome: "completed", body: "<img src=x onerror=alert(1)>\n\n**safe emphasis**" }} />);
    expect(document.querySelector("img")).toBeNull();
    expect(screen.getByText("<img src=x onerror=alert(1)>" )).toBeTruthy();
    expect(screen.getByText("safe emphasis").tagName).toBe("STRONG");
  });
});
