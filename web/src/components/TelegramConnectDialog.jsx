import React, { useCallback, useEffect, useRef, useState } from "react";
import { api } from "../lib/api.js";
import { CODE_POLL_MS, codeTimeLeft, formatCodeTime, isCodeValid, linkState } from "../lib/chatTelegram.js";
import { Button } from "./ui/button.jsx";
import { Dialog, DialogContent, DialogHeader, DialogBody } from "./ui/dialog.jsx";
import { Copy, Link as LinkIcon, Loader2, Plug, PlugZap, Unlink } from "lucide-react";

// TelegramConnectDialog: shown from the Chat page's header button.
//   channels  – current channels from GET /api/chat/channels (may be null while loading)
//   available – whether the chat service is available (chatStatus.enabled && chatStatus.available)
export function TelegramConnectDialog({ open, onOpenChange, channels, available }) {
	const [code, setCode] = useState(null);
	const [copyLabel, setCopyLabel] = useState("Copy");
	const [error, setError] = useState("");
	const [loading, setLoading] = useState(false);
	const [disconnecting, setDisconnecting] = useState(false);
	const [countdown, setCountdown] = useState(0);
	const timer = useRef(null);
	const countdownTimer = useRef(null);

	const state = linkState(channels);

	useEffect(() => () => { clearInterval(timer.current); clearInterval(countdownTimer.current); }, []);
	useEffect(() => {
		if (open) { setError(""); setCode(null); setCountdown(0); clearInterval(countdownTimer.current); }
	}, [open]);

	// Countdown timer for the code expiry display.
	useEffect(() => {
		if (!code || !isCodeValid(code.expiresAt)) { clearInterval(countdownTimer.current); return; }
		const tick = () => {
			const left = codeTimeLeft(code.expiresAt);
			setCountdown(left);
			if (left <= 0) clearInterval(countdownTimer.current);
		};
		tick();
		countdownTimer.current = setInterval(tick, 1000);
		return () => clearInterval(countdownTimer.current);
	}, [code]);

	// While a code is shown, poll GET /api/chat/channels every CODE_POLL_MS.
	useEffect(() => {
		if (!open || !code || state === "linked") return undefined;
		clearInterval(timer.current);
		timer.current = setInterval(async () => {
			try {
				const fresh = await api.getChatChannels();
				const s = linkState(fresh);
				if (s === "linked") {
					// The user linked from Telegram – refresh the parent's channels.
					onOpenChange(false);
				}
			} catch {
				// polling errors are ignored
			}
		}, CODE_POLL_MS);
		return () => clearInterval(timer.current);
	}, [open, code, state, onOpenChange]);

	const createCode = useCallback(async () => {
		setLoading(true);
		setError("");
		try {
			const result = await api.createTelegramLinkCode();
			setCode(result);
		} catch (err) {
			setError(err.message);
		} finally {
			setLoading(false);
		}
	}, []);

	const copyCode = useCallback(async () => {
		try {
			await navigator.clipboard.writeText(code.code);
			setCopyLabel("Copied!");
			setTimeout(() => setCopyLabel("Copy"), 1500);
		} catch {
			setCopyLabel("Copy failed");
			setTimeout(() => setCopyLabel("Copy"), 1500);
		}
	}, [code]);

	const disconnect = useCallback(async () => {
		setDisconnecting(true);
		setError("");
		try {
			await api.deleteTelegramLink();
			onOpenChange(false);
		} catch (err) {
			setError(err.message);
		} finally {
			setDisconnecting(false);
		}
	}, [onOpenChange]);

	if (!open) return null;

	const telegramEntry = (channels || []).find((c) => c.channel === "telegram");
	const displayName = telegramEntry?.displayName || "";
	const linkedAt = telegramEntry?.linkedAt;

	return (
		<Dialog open={open} onOpenChange={onOpenChange}>
			<DialogContent>
				<DialogHeader title="Connect Telegram" />
				{state === "linked" && <p className="sr-only" aria-live="assertive">Connected as {displayName}</p>}

				{state === "linked" && (
					<DialogBody>
						<div className="flex items-center gap-3 mb-3">
							<PlugZap className="h-5 w-5 text-emerald-400" />
							<div>
								<p className="text-sm font-medium">Connected as {displayName}</p>
								{linkedAt && <p className="text-xs text-muted-foreground">Linked {new Date(linkedAt).toLocaleString()}</p>}
							</div>
						</div>
						<p className="text-sm text-muted-foreground mb-4">
							Your agents' questions will be sent to this Telegram account. Reply to a message to answer.
						</p>
						{error && <p role="alert" className="mb-3 text-sm text-destructive">{error}</p>}
						<Button variant="danger" size="sm" onClick={disconnect} disabled={disconnecting} className="gap-1.5 min-h-[40px]">
							<Unlink className="h-3.5 w-3.5" />
							{disconnecting ? "Disconnecting…" : "Disconnect"}
						</Button>
					</DialogBody>
				)}

				{state === "blocked" && (
					<DialogBody>
						<div className="flex items-center gap-3 mb-3">
							<Plug className="h-5 w-5 text-amber-400" />
							<p className="text-sm font-medium">{displayName} (blocked)</p>
						</div>
						<p className="text-sm text-muted-foreground mb-4">
							You've blocked the bot in Telegram. Send it a message to get questions again.
						</p>
						{error && <p role="alert" className="mb-3 text-sm text-destructive">{error}</p>}
						<Button variant="danger" size="sm" onClick={disconnect} disabled={disconnecting} className="gap-1.5 min-h-[40px]">
							<Unlink className="h-3.5 w-3.5" />
							{disconnecting ? "Disconnecting…" : "Disconnect"}
						</Button>
					</DialogBody>
				)}

				{state === "none" && !code && !error && (
					<DialogBody>
						<p className="text-sm text-muted-foreground mb-4">
							Someone with this Telegram account can answer your agents' questions from Telegram.
						</p>
						<Button size="sm" onClick={createCode} disabled={loading} className="gap-1.5 min-h-[40px]">
							{loading && <Loader2 className="h-3.5 w-3.5 animate-spin" />}
							Create code
						</Button>
					</DialogBody>
				)}

				{state === "none" && code && isCodeValid(code.expiresAt) && (
					<DialogBody>
						<div className="space-y-3">
							<a
								href={code.url}
								target="_blank"
								rel="noopener noreferrer"
								className="inline-flex items-center gap-1.5 text-sm text-accent hover:underline min-h-[40px]"
							>
								<LinkIcon className="h-3.5 w-3.5" />
								Open Telegram
							</a>
							<div className="flex items-center gap-2">
								<code className="flex-1 select-all rounded-md border border-border bg-muted px-3 py-2 text-sm font-mono">
									{code.code}
								</code>
								<Button variant="secondary" size="sm" onClick={copyCode} className="gap-1.5 min-h-[40px]">
									<Copy className="h-3.5 w-3.5" />
									{copyLabel}
								</Button>
							</div>
							<p className="text-xs text-muted-foreground">
								or send this code to @{code.botUsername}
							</p>
							<p className="text-sm text-muted-foreground">
								Expires in {formatCodeTime(countdown)}
							</p>
						</div>
					</DialogBody>
				)}

				{state === "none" && code && !isCodeValid(code.expiresAt) && (
					<DialogBody>
						<p className="text-sm text-amber-400 mb-3">This code has expired.</p>
						<Button size="sm" onClick={createCode} disabled={loading} className="gap-1.5 min-h-[40px]">
							{loading && <Loader2 className="h-3.5 w-3.5 animate-spin" />}
							Create a new code
						</Button>
					</DialogBody>
				)}

				{error && state === "none" && !code && (
					<DialogBody>
						<p role="alert" className="text-sm text-destructive">{error}</p>
						<Button size="sm" onClick={createCode} disabled={loading} className="mt-2 gap-1.5 min-h-[40px]">
							{loading && <Loader2 className="h-3.5 w-3.5 animate-spin" />}
							Create code
						</Button>
					</DialogBody>
				)}
			</DialogContent>
		</Dialog>
	);
}
