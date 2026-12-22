import React, { useCallback, useEffect, useLayoutEffect, useRef, useState } from "react";
import { Button } from "./ui/button";
import { RotateCcw, ChevronDown, ChevronUp } from "lucide-react";
import { useTicker } from "../lib/useTicker";
import { taskSummary, formatDuration, formatLocalTime, formatShortTime, formatLocalTimestamp } from "../lib/taskTimes";
import { instructionsOverflow as computeInstructionsOverflow } from "../lib/instructionsOverflow";
import { api } from "../lib/api";
import { HandoffPanel, HandoffBadge } from "./handoffs/HandoffPanel";
import { currentTaskHandoff } from "../lib/currentTaskHandoff";

// ansiRe mirrors the server-side regex in internal/instances/ansi.go.
const ansiRe = /\x1b\[[0-?]*[ -/]*[@-~]|\x1b\].*?(\x07|\x1b\\)|\x1b\([a-zA-Z]/g;

function stripANSI(s) {
	return s.replace(ansiRe, "").replace(/\r(?!\n)/g, "");
}

// computeTaskJobName mirrors StoredSpec.taskJobName() in workload.go.
function taskJobName(spec) {
	return spec.workloadName ? spec.workloadName + "-task" : "task-run";
}

// maxLogLines caps the in-memory line buffer to prevent unbounded growth.
const maxLogLines = 10000;

const instructionsExpandedKey = "agenthive.taskOutput.instructionsExpanded";

function readExpandedFromStorage() {
	try {
		return localStorage.getItem(instructionsExpandedKey) === "true";
	} catch {
		return false;
	}
}

function writeExpandedToStorage(v) {
	try {
		localStorage.setItem(instructionsExpandedKey, String(v));
	} catch {
	}
}

export function TaskOutputPage({ instance, loading, onRefresh, onControlsChange, onRerun }) {
	// All hooks must be before any early return (React rules of hooks).
	const [logLines, setLogLines] = useState([]);
	const [follow, setFollow] = useState(true);
	const [reconnecting, setReconnecting] = useState(false);
	const [streamDone, setStreamDone] = useState(false);
	const [handoffs, setHandoffs] = useState([]);
	const [selectedRun, setSelectedRun] = useState(null);
	const [handoff, setHandoff] = useState(null);
	const [waitingForPod, setWaitingForPod] = useState(false);
	const scrollRef = useRef(null);
	const eventSourceRef = useRef(null);
	const followRef = useRef(follow);
	const lastEventIdRef = useRef("");
	const doneRef = useRef(false);
	const hasReceivedLineRef = useRef(false);
	const outputPollTimerRef = useRef(null);

	// Collapsible instructions state.
	const [instructionsExpanded, setInstructionsExpanded] = useState(readExpandedFromStorage);
	const [instructionsOverflow, setInstructionsOverflow] = useState(false);
	const instructionsRef = useRef(null);
	const logPreRef = useRef(null);

	followRef.current = follow;

	const id = instance ? instance.spec.id : "";
	const taskRun = instance?.spec.taskRun || 1;
	useEffect(() => {
		if (!id) return;
		let live = true;
		api.listTaskModeHandoffs(id).then((list) => { if (live) setHandoffs(list || []); }).catch(() => { if (live) setHandoffs([]); });
		return () => { live = false; };
	}, [id, taskRun, instance?.taskStatus]);
	useEffect(() => {
		if (!id) return;
		let live = true;
		api.getTaskModeHandoff(id, selectedRun || taskRun).then((value) => { if (live) setHandoff(value); }).catch(() => { if (live) setHandoff(null); });
		return () => { live = false; };
	}, [id, selectedRun, taskRun, instance?.taskStatus]);
	const isRunning =
		instance && (instance.taskStatus === "Running" || !instance.taskStatus);

	const scrollToBottom = useCallback(() => {
		if (scrollRef.current) {
			scrollRef.current.scrollTop = scrollRef.current.scrollHeight;
		}
	}, []);

	const handleScroll = useCallback(() => {
		if (!scrollRef.current) return;
		const el = scrollRef.current;
		const atBottom =
			el.scrollHeight - el.scrollTop - el.clientHeight < 50;
		if (followRef.current && !atBottom) {
			setFollow(false);
		} else if (!followRef.current && atBottom) {
			setFollow(true);
		}
	}, []);

	// Stop polling for taskOutput (used after done when taskOutput is missing).
	const stopOutputPoll = useCallback(() => {
		if (outputPollTimerRef.current) {
			clearInterval(outputPollTimerRef.current);
			outputPollTimerRef.current = null;
		}
	}, []);

	// Measure whether instructions overflow the two-line clamp.
	// Uses the pure instructionsOverflow function so the decision is
	// stable regardless of the current expanded/collapsed state.
	useLayoutEffect(() => {
		const el = instructionsRef.current;
		if (!el) return;
		const check = () => {
			const style = getComputedStyle(el);
			const lineHeight = parseFloat(style.lineHeight);
			const paddingTop = parseFloat(style.paddingTop);
			const paddingBottom = parseFloat(style.paddingBottom);
			setInstructionsOverflow(
				computeInstructionsOverflow(
					el.scrollHeight,
					lineHeight,
					paddingTop,
					paddingBottom,
				),
			);
		};
		check();
		const ro = new ResizeObserver(check);
		ro.observe(el);
		return () => ro.disconnect();
	}, [instance?.spec.taskInstructions]);

	// Re-pin to bottom when the log <pre> is resized (e.g. because the
	// instructions panel expanded and shrank the available height).
	useEffect(() => {
		const el = logPreRef.current;
		if (!el) return;
		const ro = new ResizeObserver(() => {
			if (followRef.current) {
				requestAnimationFrame(scrollToBottom);
			}
		});
		ro.observe(el);
		return () => ro.disconnect();
	}, [scrollToBottom]);

	// Open SSE stream when task is running. Effect depends only on
	// instance and isRunning — follow is read from a ref to avoid
	// re-opening on every scroll toggle.
	useEffect(() => {
		setLogLines([]);
		setStreamDone(false);
		setReconnecting(false);
		setWaitingForPod(false);
		lastEventIdRef.current = "";
		doneRef.current = false;
		hasReceivedLineRef.current = false;
		stopOutputPoll();
	}, [id, taskRun, stopOutputPoll]);

	useEffect(() => {
		if (!isRunning || !id) return;

		let es = null;
		let retryTimer = null;
		let cancelled = false;

		const openStream = (lastEventId) => {
			if (cancelled || doneRef.current) return;

			// Close existing connection.
			if (es) {
				es.close();
			}

			const url = new URL(
				`/api/instances/${id}/logs`,
				window.location.origin
			);
			url.searchParams.set("follow", "true");
			url.searchParams.set("tailLines", "1000");
			if (lastEventId) {
				url.searchParams.set("lastEventId", lastEventId);
			}

			es = new EventSource(url.toString());
			eventSourceRef.current = es;
			setReconnecting(false);
			setWaitingForPod(false);

			// Use addEventListener for named "chunk" events — onmessage
			// only receives anonymous events, not named ones.
			es.addEventListener("chunk", (event) => {
				setReconnecting(false);
				setWaitingForPod(false);
				hasReceivedLineRef.current = true;
				// Track last event ID for manual reconnects.
				if (event.lastEventId) {
					lastEventIdRef.current = event.lastEventId;
				}
				const line = event.data;
				setLogLines((prev) => {
					const next = [...prev, line];
					if (next.length > maxLogLines) {
						return next.slice(next.length - maxLogLines);
					}
					return next;
				});
				if (followRef.current) {
					requestAnimationFrame(scrollToBottom);
				}
			});

			es.addEventListener("done", () => {
				if (cancelled || doneRef.current) return;
				doneRef.current = true;
				setStreamDone(true);
				if (es) {
					es.close();
				}
				eventSourceRef.current = null;
				// Refresh the instance to pick up the terminal status.
				if (onRefresh) {
					onRefresh();
				}
			});

			es.onerror = (err) => {
				if (cancelled || doneRef.current) return;

				if (!es) return;

				if (es.readyState === EventSource.CONNECTING) {
					setReconnecting(true);
					return;
				}

				// CLOSED — connection truly dead (non-200 response, etc.).
				// Determine what message to show based on whether we've
				// ever received a line.
				if (!hasReceivedLineRef.current) {
					setWaitingForPod(true);
				}

				es.close();
				eventSourceRef.current = null;

				// Call onRefresh so the page converges: a 410 means the
				// task finished and taskOutput will appear.
				if (onRefresh) {
					onRefresh();
				}

				// Retry after a short delay if the task is still
				// presumably running (no streamDone yet).
				if (!doneRef.current) {
					setReconnecting(true);
					retryTimer = setTimeout(
						() => openStream(lastEventIdRef.current),
						3000
					);
				}
			};
		};

		openStream();

		return () => {
			cancelled = true;
			if (retryTimer) {
				clearTimeout(retryTimer);
			}
			if (es) {
				es.close();
			}
			eventSourceRef.current = null;
		};
	}, [id, isRunning, taskRun, onRefresh, scrollToBottom]);

	// After done, if the instance is finished but taskOutput is missing,
	// poll for it (the controller captures it after the Job completes).
	useEffect(() => {
		if (!streamDone || !instance) return;
		const finished =
			instance.taskStatus === "Succeeded" ||
			instance.taskStatus === "Failed";
		if (!finished || instance.taskOutput) return;

		// Already polling or instance will refresh from the parent effect.
		let elapsed = 0;
		const maxWait = 60000; // 60 s

		outputPollTimerRef.current = setInterval(() => {
			elapsed += 3000;
			if (elapsed >= maxWait || instance.taskOutput) {
				stopOutputPoll();
			}
			if (onRefresh) {
				onRefresh();
			}
		}, 3000);

		return stopOutputPoll;
	}, [streamDone, instance, onRefresh, stopOutputPoll]);

	useEffect(() => {
		if (!onControlsChange) return;
		onControlsChange(
			<div className="flex items-center gap-3">
				{reconnecting && <span className="text-xs text-muted-foreground">{waitingForPod ? "Waiting for the task container to start…" : "Reconnecting…"}</span>}
				<label className="flex items-center gap-1 text-xs text-muted-foreground cursor-pointer">
					<input type="checkbox" checked={follow} onChange={(event) => setFollow(event.target.checked)} />
					Follow
				</label>
				<Button variant="ghost" size="sm" onClick={onRefresh}>Refresh</Button>
				{(instance.taskStatus === "Succeeded" || instance.taskStatus === "Failed") && onRerun && (
					<Button variant="secondary" size="sm" onClick={onRerun}>
						<RotateCcw className="h-3.5 w-3.5" /> Re-run
					</Button>
				)}
			</div>
		);
		return () => onControlsChange(null);
	}, [follow, instance?.taskStatus, onControlsChange, onRefresh, onRerun, reconnecting, waitingForPod]);

	if (loading) {
		return <p className="text-sm text-muted-foreground">Loading…</p>;
	}

	if (!instance) {
		return <p className="text-sm text-destructive">This instance no longer exists.</p>;
	}

	const taskInstructions = instance.spec.taskInstructions;
	const showInstructions = !!taskInstructions;

	const toggleInstructions = () => {
		const next = !instructionsExpanded;
		setInstructionsExpanded(next);
		writeExpandedToStorage(next);
	};

	return (
		<div className="flex h-full min-h-0 flex-col gap-3 p-4">
			{showInstructions && (
				<div className="shrink-0">
					<div className="text-sm mb-1">
						<span className="font-medium text-foreground">Instructions:</span>
					</div>
					<div className="rounded-md border border-border bg-muted/30 px-3 py-2">
						<div
							ref={instructionsRef}
							className={`whitespace-pre-wrap text-xs text-muted-foreground ${
								instructionsExpanded
									? "max-h-[33vh] overflow-y-auto"
									: "line-clamp-2"
							}`}
						>
							{taskInstructions}
						</div>
					</div>
					{instructionsOverflow && (
						<button
							className="mt-1 flex items-center gap-1 text-xs text-primary hover:underline"
							onClick={toggleInstructions}
							aria-expanded={instructionsExpanded}
						>
							{instructionsExpanded ? (
								<>
									<ChevronUp className="h-3.5 w-3.5" /> Show less
								</>
							) : (
								<>
									<ChevronDown className="h-3.5 w-3.5" /> Show more
								</>
							)}
						</button>
					)}
				</div>
			)}

			<div className="shrink-0">
				<TaskSummaryBar instance={instance} isRunning={isRunning} />
			</div>
			{(handoff || handoffs.length > 0) && <div className="shrink-0 max-h-[35vh] overflow-y-auto space-y-2">
				{handoffs.length > 1 && <label className="flex items-center gap-2 text-xs text-muted-foreground">Handoff run
					<select className="rounded border border-border bg-background px-2 py-1 text-foreground" value={selectedRun || taskRun} onChange={(event) => setSelectedRun(Number(event.target.value))}>
						{handoffs.map((item) => <option key={item.run} value={item.run}>Run {item.run} · {item.outcome || item.state}</option>)}
					</select>
				</label>}
				<HandoffPanel handoff={handoff} />
			</div>}

			{isRunning ? (
				<div className="flex min-h-0 flex-1 flex-col">
					<p className="text-sm text-muted-foreground mb-2 shrink-0">
						{waitingForPod
							? "Waiting for the task container to start…"
							: "Still running -- showing the live log."}
					</p>
					<pre
						ref={(node) => {
							scrollRef.current = node;
							logPreRef.current = node;
						}}
						onScroll={handleScroll}
						className="min-h-0 flex-1 whitespace-pre-wrap rounded-md border border-border bg-muted/30 p-4 text-xs font-mono overflow-y-auto"
					>
						{logLines.join("\n")}
					</pre>
				</div>
			) : instance.taskOutput ? (
				<pre ref={logPreRef} className="min-h-0 flex-1 whitespace-pre-wrap rounded-md border border-border bg-muted/30 p-4 text-xs font-mono overflow-y-auto">
					{stripANSI(instance.taskOutput)}
				</pre>
			) : (
				<p className="text-sm text-muted-foreground">
					Task {instance.taskStatus === "Failed" ? "failed" : "finished"}, but no output was captured (its pod's log
					may already be gone -- check <code>kubectl describe job/{taskJobName(instance.spec)} -n {instance.spec.namespace}</code> for anything Kubernetes
					itself recorded).
				</p>
			)}
		</div>
	);
}

// Summary bar above the task log: start, end, duration, status.
function TaskSummaryBar({ instance, isRunning }) {
  const handoff = !isRunning && instance.taskStatus ? currentTaskHandoff(instance) : null;
	const startedAt = instance.taskStartedAt ? new Date(instance.taskStartedAt) : null;
	const completedAt = instance.taskCompletedAt ? new Date(instance.taskCompletedAt) : null;
	const isFinished = !isRunning && instance.taskStatus;

	useTicker(isRunning && !!startedAt);

	const parts = [];
	if (startedAt) {
		parts.push(
			<span key="start" title={formatLocalTimestamp(startedAt)}>
				Started {formatLocalTime(startedAt)}
			</span>
		);
	}
	if (completedAt) {
		parts.push(
			<span key="end" title={formatLocalTimestamp(completedAt)}>
				· Finished {formatShortTime(completedAt)}
			</span>
		);
	}
	if (startedAt && completedAt) {
		parts.push(
			<span key="dur">
				· {formatDuration(completedAt.getTime() - startedAt.getTime())}
			</span>
		);
	}
	if (startedAt && isRunning) {
		parts.push(
			<span key="dur">
				· {formatDuration(Date.now() - startedAt.getTime())}
			</span>
		);
	}
	if (isFinished) {
		parts.push(
			<span key="status">{instance.taskStatus}</span>
		);
	}
 if (parts.length === 0) return null;

  return (
    <div className="flex items-center gap-2 rounded-md border border-border bg-muted/30 px-3 py-2 text-xs text-muted-foreground">
      {parts.map((p, i) => (
        <React.Fragment key={i}>
          {p}
        </React.Fragment>
      ))}
      {handoff && <HandoffBadge handoff={handoff} />}
    </div>
  );
}
