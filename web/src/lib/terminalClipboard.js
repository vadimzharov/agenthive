// Clipboard behavior shared by every in-browser terminal (issue #60):
// AgentHive's own xterm.js (ExecTerminal.jsx -- the instance Shell tab and
// the saved-config "Access files" shell) and ttyd's bundled xterm.js inside
// the agent-terminal iframe (AgentTerminalPage.jsx).
//
// Out of the box, xterm.js on Linux/Windows sends Ctrl+C to the app as ^C
// even when text is selected -- only macOS gets a copy shortcut, because
// Cmd+C is a browser shortcut that never reaches the terminal. The handler
// here follows the Windows Terminal / VS Code convention instead:
//   - Ctrl+C with a selection copies (and is NOT sent); without one it
//     still sends ^C.
//   - Ctrl+Shift+C / Ctrl+Insert copy the selection.
//   - Ctrl+V / Ctrl+Shift+V paste (handed to the browser's own paste event,
//     which xterm.js already turns into terminal input).
//
// `win` is the window that owns the terminal: for ttyd's terminal that's
// the iframe's window, whose document is the focused one -- Chrome
// rejects navigator.clipboard.writeText from an unfocused document.

export const COPY_HINT = "Copy: select text (auto-copied) or Ctrl+C with a selection · Paste: Ctrl+V / Ctrl+Shift+V · Upload: drop files or paste images · Links: click to open";
// Agent TTY tabs (ttyd + tmux with `mouse on`, issue #83): the wheel
// scrolls tmux's history, and a plain drag is a tmux (or opencode TUI)
// selection, copied on release via OSC 52. Shift/Option forces a raw
// xterm.js selection instead. Links: a plain click opens them in a new tab
// (checked live with tmux `mouse on`, issue #537).
export const TTY_HINT = "Scroll: mouse wheel · Copy: drag (copied on release), or Shift+drag (Option+drag on Mac) for a raw selection · Paste: Ctrl+V / Ctrl+Shift+V · Upload: drop files or paste images · Links: click to open";

// Fallback for non-secure contexts (plain-HTTP AgentHive), where
// navigator.clipboard is undefined: copy through a throwaway textarea.
function execCommandCopy(win, text) {
  const doc = win.document;
  const prev = doc.activeElement;
  const ta = doc.createElement("textarea");
  ta.value = text;
  ta.setAttribute("readonly", "");
  ta.style.position = "fixed";
  ta.style.opacity = "0";
  doc.body.appendChild(ta);
  ta.select();
  let copied = false;
  try {
    copied = doc.execCommand("copy");
  } catch {
    // Nothing more we can do without a clipboard API.
  }
  ta.remove();
  prev?.focus?.();
  return copied;
}

export function writeClipboard(win, text) {
  if (!text) return Promise.resolve(false);
  const clip = win.navigator.clipboard;
  if (clip?.writeText) {
    try {
      return Promise.resolve(clip.writeText(text)).then(() => true, () => execCommandCopy(win, text));
    } catch {
      return Promise.resolve(execCommandCopy(win, text));
    }
  }
  return Promise.resolve(execCommandCopy(win, text));
}

// Returns the function to pass to term.attachCustomKeyEventHandler.
export function clipboardKeyHandler(term, win = window) {
  return (e) => {
    if (e.type !== "keydown") return true;
    const k = e.key.toLowerCase();
    const ctrlOnly = e.ctrlKey && !e.altKey && !e.metaKey;
    if (!ctrlOnly) return true;

    const isCopy = k === "c" || (e.key === "Insert" && !e.shiftKey);
    if (isCopy && term.hasSelection()) {
      writeClipboard(win, term.getSelection());
      term.clearSelection();
      e.preventDefault();
      return false;
    }
    // Ctrl+Shift+C with nothing selected: swallow it rather than sending
    // ^C (Shift changes nothing in what xterm.js would send) -- it's
    // never meant as an interrupt.
    if (k === "c" && e.shiftKey) {
      e.preventDefault();
      return false;
    }
    // Returning false without preventDefault lets the browser's own paste
    // happen; xterm.js picks it up from the resulting paste event.
    if (k === "v") return false;
    return true;
  };
}

// Copy-on-select, like ttyd's own page already does. Returns a disposable.
export function copyOnSelect(term, win = window) {
  return term.onSelectionChange(() => {
    if (term.hasSelection()) writeClipboard(win, term.getSelection());
  });
}

function decodeBase64Utf8(win, b64) {
  const bin = win.atob(b64);
  const bytes = new Uint8Array(bin.length);
  for (let i = 0; i < bin.length; i++) bytes[i] = bin.charCodeAt(i);
  return new TextDecoder().decode(bytes);
}

// OSC 52 ("ESC ] 52 ; <targets> ; <base64> BEL") is how TUIs such as
// opencode -- and tmux, with set-clipboard on -- put text on the
// terminal's clipboard. ttyd 1.7.7 registers no handler for it, so it
// was silently dropped. Only writes are honored: a "?" payload is a
// request to READ the user's clipboard back into the app, which we never
// answer.
export function registerOsc52(term, win = window) {
  return term.parser.registerOscHandler(52, (data) => {
    const sep = data.indexOf(";");
    if (sep < 0) return true;
    const payload = data.slice(sep + 1);
    if (payload === "" || payload === "?") return true;
    try {
      writeClipboard(win, decodeBase64Utf8(win, payload));
    } catch {
      // Malformed base64 -- ignore, same as a real terminal would.
    }
    return true;
  });
}
