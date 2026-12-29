import React, { useCallback, useEffect, useRef, useState } from "react";
import { api } from "../../lib/api.js";
import { TELEGRAM_STATE_POLL_MAX_MS, TELEGRAM_STATE_POLL_MS, shouldPollState, telegramStateLabel, telegramStateTone } from "../../lib/chatTelegram.js";
import { CardBody, SettingCard, SettingRow, StatusBadge } from "./SettingCard";
import { Button } from "../ui/button.jsx";
import { Input } from "../ui/input.jsx";
import { ConfirmDialog } from "../ui/confirm-dialog.jsx";
import { Dialog, DialogContent, DialogHeader, DialogBody, DialogFooter } from "../ui/dialog.jsx";
import { Loader2 } from "lucide-react";

// TelegramSettingsCard: admin card in Settings → Chat for the Telegram bot token.
//   chatStatus – the chat status from GET /api/chat
export function TelegramSettingsCard({ chatStatus }) {
	const enabled = !!chatStatus?.enabled;
	const available = enabled && !!chatStatus?.available;

	const [settings, setSettings] = useState(null);
	const [token, setToken] = useState("");
	const [saving, setSaving] = useState(false);
	const [error, setError] = useState("");
	const [replaceOpen, setReplaceOpen] = useState(false);
	const [removeOpen, setRemoveOpen] = useState(false);
	const [replaceToken, setReplaceToken] = useState("");
	const [replaceSaving, setReplaceSaving] = useState(false);
	const [replaceError, setReplaceError] = useState("");
	const timer = useRef(null);

	useEffect(() => () => clearInterval(timer.current), []);

	// Load the Telegram settings when chat becomes available.
	useEffect(() => {
		if (!available) return undefined;
		(async () => {
			try {
				const s = await api.getTelegramSettings();
				setSettings(s);
			} catch {
				// If the route doesn't exist yet, treat as not configured.
				setSettings({ configured: false });
			}
		})();
	}, [available]);

	// Poll while state is "starting", for at most 60 seconds.
	useEffect(() => {
		if (!settings || !shouldPollState(settings.state)) return undefined;
		const start = Date.now();
		clearInterval(timer.current);
		timer.current = setInterval(async () => {
			try {
				const fresh = await api.getTelegramSettings();
				setSettings(fresh);
				if (!shouldPollState(fresh.state)) clearInterval(timer.current);
			} catch {
				// polling errors are ignored
			}
			if (Date.now() - start > TELEGRAM_STATE_POLL_MAX_MS) {
				clearInterval(timer.current);
			}
		}, TELEGRAM_STATE_POLL_MS);
		return () => clearInterval(timer.current);
	}, [settings && settings.state]);

	const saveToken = useCallback(async () => {
		if (!token.trim()) return;
		setSaving(true);
		setError("");
		try {
			const s = await api.setTelegramSettings({ token: token.trim() });
			setSettings(s);
			setToken("");
		} catch (err) {
			setError(err.message);
		} finally {
			setSaving(false);
		}
	}, [token]);

	const replaceTokenAction = useCallback(async () => {
		if (!replaceToken.trim()) return;
		setReplaceSaving(true);
		setReplaceError("");
		try {
			const s = await api.setTelegramSettings({ token: replaceToken.trim() });
			setSettings(s);
			setReplaceOpen(false);
			setReplaceToken("");
		} catch (err) {
			setReplaceError(err.message);
		} finally {
			setReplaceSaving(false);
		}
	}, [replaceToken]);

	const removeToken = useCallback(async () => {
		try {
			await api.deleteTelegramSettings();
			setSettings({ configured: false });
		} catch (err) {
			throw err;
		}
	}, []);

	if (!chatStatus) return <p className="text-sm text-muted-foreground">Loading…</p>;
	if (!enabled || !available) return null;

	return (
		<>
			{!settings?.configured && (
				<SettingCard id="chat-telegram" title="Telegram" help="Connect your agents to Telegram so you can answer questions from there.">
					<SettingRow label="Set up" help="Use a bot only for AgentHive: two programs can't read the same bot's messages.">
						<div className="space-y-3 text-sm">
							<ol className="list-decimal list-inside space-y-1 text-muted-foreground">
								<li>Open @BotFather in Telegram and create a new bot.</li>
								<li>Copy the token BotFather gives you.</li>
								<li>Paste it below and save.</li>
							</ol>
							<div className="flex items-center gap-2">
								<Input
									type="password"
									autoComplete="off"
									placeholder="Bot token"
									value={token}
									onChange={(e) => setToken(e.target.value)}
									className="max-w-[16rem]"
									aria-label="Bot token"
								/>
								<Button size="sm" onClick={saveToken} disabled={saving || !token.trim()} className="min-h-[40px]">
									{saving && <Loader2 className="h-3.5 w-3.5 animate-spin" />}
									Save
								</Button>
							</div>
							{error && <p role="alert" className="text-sm text-destructive">{error}</p>}
						</div>
					</SettingRow>
				</SettingCard>
			)}

			{settings?.configured && (
				<SettingCard
					id="chat-telegram"
					title="Telegram"
					help="Bot token is set."
					badge={settings.state ? <StatusBadge tone={telegramStateTone(settings.state)}>{telegramStateLabel(settings.state)}</StatusBadge> : null}
				>
					<SettingRow label="Bot name" help="The Telegram username of the bot.">
						<span className="text-sm">{settings.botUsername || "—"}</span>
					</SettingRow>
					{settings.error && (
						<SettingRow label="Error">
							<p className="text-sm text-destructive">{settings.error}</p>
						</SettingRow>
					)}
					<CardBody>
						<div className="flex gap-2">
							<Button variant="outline" size="sm" onClick={() => { setReplaceOpen(true); setReplaceToken(""); setReplaceError(""); }} className="min-h-[40px]">
								Replace token
							</Button>
							<Button variant="danger" size="sm" onClick={() => setRemoveOpen(true)} className="min-h-[40px]">
								Remove
							</Button>
						</div>
					</CardBody>
				</SettingCard>
			)}

			{/* Replace token dialog */}
			<Dialog open={replaceOpen} onOpenChange={(open) => { if (!replaceSaving) setReplaceOpen(open); }}>
				<DialogContent>
					<DialogHeader
						title="Replace Telegram bot token"
						description="This disconnects all linked Telegram accounts. Users will need to link again."
					/>
					<DialogBody>
						<Input
							type="password"
							autoComplete="off"
							placeholder="New bot token"
							value={replaceToken}
							onChange={(e) => setReplaceToken(e.target.value)}
							aria-label="New bot token"
						/>
						{replaceError && <p role="alert" className="mt-2 text-sm text-destructive">{replaceError}</p>}
					</DialogBody>
					<DialogFooter>
						<Button variant="secondary" size="sm" onClick={() => setReplaceOpen(false)} disabled={replaceSaving} className="min-h-[40px]">
							Cancel
						</Button>
						<Button variant="danger" size="sm" onClick={replaceTokenAction} disabled={replaceSaving || !replaceToken.trim()} className="min-h-[40px]">
							{replaceSaving ? "Saving…" : "Replace"}
						</Button>
					</DialogFooter>
				</DialogContent>
			</Dialog>

			{/* Remove token confirmation */}
			<ConfirmDialog
				open={removeOpen}
				onOpenChange={setRemoveOpen}
				title="Remove Telegram bot token?"
				description="All users will be disconnected. Their linked accounts are removed."
				confirmLabel="Remove"
				destructive
				onConfirm={removeToken}
			/>
		</>
	);
}
