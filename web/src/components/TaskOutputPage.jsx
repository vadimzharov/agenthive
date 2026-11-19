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

export function TaskOutputPage({ instance, loading, onBack }) {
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

	const name = instance.spec.name;
	const isRunning = instance.taskStatus === "Running" || !instance.taskStatus;

	// Live log state.
	const [logLines, setLogLines] = useState([]);
	const [follow, setFollow] = useState(true);
	const [reconnecting, setReconnecting] = useState(false);
	const scrollRef = useRef(null);
	const eventSourceRef = useRef(null);
	const logLinesRef = useRef(logLines);
	logLinesRef.current = logLines;

	const scrollToBottom = useCallback(() => {
		if (scrollRef.current) {
			scrollRef.current.scrollTop = scrollRef.current.scrollHeight;
		}
	}, []);

	const handleScroll = useCallback(() => {
		if (!scrollRef.current) return;
		const el = scrollRef.current;
		const atBottom = el.scrollHeight - el.scrollTop - el.clientHeight < 50;
		if (follow && !atBottom) {
			setFollow(false);
		} else if (!follow && atBottom) {
			setFollow(true);
		}
	}, [follow]);

	// Open SSE stream when task is running.
	useEffect(() => {
		if (!isRunning) return;

		const openStream = () => {
			const es = new EventSource(`/api/instances/${name}/logs?follow=true&tailLines=1000`);
			eventSourceRef.current = es;
			setReconnecting(false);

			es.onmessage = (event) => {
				// EventSource dispatches all SSE events (chunk, done, error) as onmessage.
				// We need to check event.type or parse the data.
				const lines = event.data.split("\n");
				setLogLines((prev) => [...prev, ...lines]);
				if (follow) {
					requestAnimationFrame(scrollToBottom);
				}
			};

			es.addEventListener("done", () => {
				es.close();
				eventSourceRef.current = null;
			});

			es.onerror = () => {
				es.close();
				eventSourceRef.current = null;
				// Check if task is still running before reconnecting.
				// EventSource will auto-reconnect, but we want to show "Reconnecting".
				setReconnecting(true);
			};
		};

		openStream();

		return () => {
			if (eventSourceRef.current) {
				eventSourceRef.current.close();
				eventSourceRef.current = null;
			}
		};
	}, [name, isRunning, follow, scrollToBottom]);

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
