import React, { useCallback, useEffect, useRef, useState } from "react";
import { ArrowLeft } from "lucide-react";
import { Button } from "./ui/button";
import { PhaseBadge } from "./ui/badge";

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

export function TaskOutputPage({ instance, loading, onBack, onRefresh }) {
	// All hooks must be before any early return (React rules of hooks).
	const [logLines, setLogLines] = useState([]);
	const [follow, setFollow] = useState(true);
	const [reconnecting, setReconnecting] = useState(false);
	const [streamDone, setStreamDone] = useState(false);
	const scrollRef = useRef(null);
	const eventSourceRef = useRef(null);
	const followRef = useRef(follow);
	const pendingLinesRef = useRef([]);

	followRef.current = follow;

	const name = instance ? instance.spec.name : "";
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

	// Open SSE stream when task is running. Effect depends only on name
	// and isRunning — follow is read from a ref to avoid re-opening on
	// every scroll toggle.
	useEffect(() => {
		if (!isRunning || !name) return;

		let es = null;
		let retryTimer = null;
		let done = false;

		const openStream = () => {
			if (done) return;

			// Close existing connection.
			if (es) {
				es.close();
			}

			es = new EventSource(
				`/api/instances/${name}/logs?follow=true&tailLines=1000`
			);
			eventSourceRef.current = es;
			setReconnecting(false);

			// Use addEventListener for named "chunk" events — onmessage
			// only receives anonymous events, not named ones.
			es.addEventListener("chunk", (event) => {
				setReconnecting(false);
				const line = event.data;
				setLogLines((prev) => {
					const next = [...prev, line];
					// Cap in-memory lines.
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
				if (done) return;
				done = true;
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

			es.onerror = () => {
				// Do NOT close the EventSource — closing disables
				// automatic reconnect and Last-Event-ID resume.
				// Just update the UI state.
				if (es && es.readyState === EventSource.CONNECTING) {
					setReconnecting(true);
				}
				// If the error means the connection is truly dead
				// (CLOSED), we need to close and retry manually.
				if (es && es.readyState === EventSource.CLOSED) {
					es.close();
					eventSourceRef.current = null;
					// Retry after a short delay if the task is still
					// presumably running (no streamDone yet).
					if (!done) {
						setReconnecting(true);
						retryTimer = setTimeout(openStream, 3000);
					}
				}
			};
		};

		openStream();

		return () => {
			done = true;
			if (retryTimer) {
				clearTimeout(retryTimer);
			}
			if (es) {
				es.close();
			}
			eventSourceRef.current = null;
		};
	}, [name, isRunning, onRefresh, scrollToBottom]);

	if (loading) {
		return <p className="text-sm text-muted-foreground">Loading…</p>;
	}

	if (!instance) {
		return (
			<div>
				<p className="text-sm text-destructive mb-4">This instance no longer exists.</p>
				<Button variant="secondary" onClick={onBack}>
					<ArrowLeft className="h-4 w-4" /> Back to Agents
				</Button>
			</div>
		);
	}

	return (
		<div>
			<div className="flex items-center gap-3 mb-4">
				<Button variant="ghost" size="sm" onClick={onBack}>
					<ArrowLeft className="h-3.5 w-3.5" /> Agents
				</Button>
				<span className="font-medium text-sm">{name}</span>
				<PhaseBadge phase={instance.phase} title={instance.message || ""} />
			</div>

			<p className="text-sm text-muted-foreground mb-3">
				<span className="font-medium text-foreground">Instructions:</span> {instance.spec.taskInstructions}
			</p>

			{isRunning ? (
				<div>
					<div className="flex items-center justify-between mb-2">
						<p className="text-sm text-muted-foreground">
							Still running -- showing the live log.
						</p>
						<div className="flex items-center gap-2">
							{reconnecting && (
								<span className="text-xs text-muted-foreground">Reconnecting…</span>
							)}
							<label className="flex items-center gap-1 text-xs text-muted-foreground cursor-pointer">
								<input
									type="checkbox"
									checked={follow}
									onChange={(e) => setFollow(e.target.checked)}
								/>
								Follow
							</label>
						</div>
					</div>
					<pre
						ref={scrollRef}
						onScroll={handleScroll}
						className="whitespace-pre-wrap rounded-md border border-border bg-muted/30 p-4 text-xs font-mono max-h-[70vh] overflow-y-auto"
					>
						{logLines.join("\n")}
					</pre>
				</div>
			) : instance.taskOutput ? (
				<pre className="whitespace-pre-wrap rounded-md border border-border bg-muted/30 p-4 text-xs font-mono max-h-[70vh] overflow-y-auto">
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
