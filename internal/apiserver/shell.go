package apiserver

import (
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"sync"

	"github.com/gorilla/websocket"
	"k8s.io/client-go/tools/remotecommand"

	"github.com/vadimzharov/agenthive/internal/instances"
)

// shellUpgrader deliberately leaves CheckOrigin at gorilla/websocket's
// default (reject a cross-origin upgrade unless Origin's host matches
// Host) rather than the common "return true" shortcut: this dashboard
// has no auth layer of its own (see this package's own doc comment in
// server.go), so same-origin enforcement here is one cheap guard worth
// keeping, not giving up for convenience.
var shellUpgrader = websocket.Upgrader{}

// wsMessage is the JSON envelope for every message on the shell
// WebSocket, in both directions -- "stdin"/"resize" sent by the browser,
// "stdout" sent back. A single JSON shape, not a binary framing, keeps
// this easy to inspect/debug; shell traffic is low-bandwidth text, so
// the overhead doesn't matter.
type wsMessage struct {
	Type string `json:"type"`
	Data string `json:"data,omitempty"`
	Cols uint16 `json:"cols,omitempty"`
	Rows uint16 `json:"rows,omitempty"`
}

// shellAsRoot and shellAsAgent are the only valid values for the ?as=
// query parameter on GET /api/instances/{name}/shell. Both are accepted
// for backward compatibility but ignored: the container already runs as
// the agent user (UID 1000), so there is no root vs agent distinction.
const shellAsRoot = "root"
const shellAsAgent = "agent"

// parseShellAs validates the ?as= query parameter. Returns the value for
// "root" or "agent", and an error for anything else. The value is NOT
// used — both modes behave identically since the container runs as the
// agent user. The error is returned BEFORE the WebSocket upgrade so it
// can be reported as a normal 400 JSON response.
func parseShellAs(q string) (string, error) {
	switch q {
	case "", shellAsRoot:
		return shellAsRoot, nil
	case shellAsAgent:
		return shellAsAgent, nil
	default:
		return "", fmt.Errorf("invalid ?as=%q: must be root or agent", q)
	}
}

// handleInstanceShell opens a real interactive shell inside one
// instance's main container -- AgentHive's own backend acting as its
// own `kubectl exec` client (instances.Provisioner.Exec or ExecAgent,
// which talk to the Kubernetes API's pods/exec subresource directly),
// bridged to the browser over this WebSocket, which the dashboard
// renders with xterm.js. The ?as= query parameter controls whether the
// shell runs as root (default, backward compatible) or as the agent's
// uid/gid (drops privileges via su-exec).
func (s *Server) handleInstanceShell(w http.ResponseWriter, r *http.Request) {
	// Use instanceFor to resolve + owner-check.
	spec, _, _ := s.instanceFor(w, r)
	if spec == nil {
		return
	}

	as, err := parseShellAs(r.URL.Query().Get("as"))
	if err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}

	// Resolved (and any error reported as a normal HTTP response) BEFORE
	// upgrading -- once upgraded there's no clean way back to a JSON
	// error body, only closing the socket with a message.
	target, err := s.provisioner.ResolveShellTargetByID(r.Context(), spec.ID)
	if err != nil {
		switch {
		case errors.Is(err, instances.ErrNotFound):
			writeError(w, http.StatusNotFound, err)
		case errors.Is(err, instances.ErrPodNotRunning):
			writeError(w, http.StatusBadRequest, err)
		default:
			writeError(w, http.StatusInternalServerError, err)
		}
		return
	}

	execFunc := func(stdin io.Reader, stdout io.Writer, sizeQueue remotecommand.TerminalSizeQueue) error {
		// Both ?as=root and ?as=agent behave identically: the container
		// already runs as the agent user (UID 1000). ExecAgent prints a
		// banner; Exec goes straight to the shell. Either is fine.
		_ = as
		return s.provisioner.ExecAgentByID(r.Context(), target, stdin, stdout, sizeQueue)
	}

	serveExecWebSocket(w, r, "shell for "+spec.ID, execFunc)
}

// serveExecWebSocket upgrades to the shell WebSocket protocol (wsMessage)
// and bridges it to exec -- shared by the instance Shell tab and the
// saved-config editor (configeditor.go), which only differ in which pod
// exec targets. Callers run their pre-flight checks before calling this:
// once upgraded, errors can only be written into the terminal itself.
func serveExecWebSocket(w http.ResponseWriter, r *http.Request, logName string, exec func(stdin io.Reader, stdout io.Writer, sizeQueue remotecommand.TerminalSizeQueue) error) {
	conn, err := shellUpgrader.Upgrade(w, r, nil)
	if err != nil {
		log.Printf("%s: websocket upgrade: %v", logName, err)
		return
	}
	defer conn.Close()

	stdinR, stdinW := io.Pipe()
	defer stdinW.Close()
	sizeCh := make(chan remotecommand.TerminalSize, 1)

	var writeMu sync.Mutex
	writeJSON := func(msg wsMessage) error {
		writeMu.Lock()
		defer writeMu.Unlock()
		return conn.WriteJSON(msg)
	}

	// Reads browser->server messages (keystrokes, resize events) until
	// the connection closes, feeding stdinW/sizeCh. exec's Stream call
	// below blocks reading stdinR, so this has to run concurrently with
	// it, not before.
	go func() {
		defer stdinW.Close()
		for {
			var msg wsMessage
			if err := conn.ReadJSON(&msg); err != nil {
				return
			}
			switch msg.Type {
			case "stdin":
				if _, err := stdinW.Write([]byte(msg.Data)); err != nil {
					return
				}
			case "resize":
				select {
				case sizeCh <- remotecommand.TerminalSize{Width: msg.Cols, Height: msg.Rows}:
				default:
					// A resize is already queued and not yet consumed --
					// fine to drop, Next() picks up whichever arrives
					// first, and another resize event is right behind
					// this one if the window is still being dragged.
				}
			}
		}
	}()

	stdout := &wsWriter{write: writeJSON}
	sizeQueue := &wsSizeQueue{ch: sizeCh}

	if err := exec(stdinR, stdout, sizeQueue); err != nil {
		log.Printf("%s: exec: %v", logName, err)
		_ = writeJSON(wsMessage{Type: "stdout", Data: "\r\n[session ended: " + err.Error() + "]\r\n"})
	}
}

// wsWriter adapts the shell WebSocket connection to an io.Writer for
// Exec's Stdout -- every Write becomes one "stdout" message. Goes
// through the same mutex-guarded writeJSON serveExecWebSocket builds,
// since gorilla/websocket connections don't allow concurrent writers.
type wsWriter struct {
	write func(wsMessage) error
}

func (w *wsWriter) Write(p []byte) (int, error) {
	if err := w.write(wsMessage{Type: "stdout", Data: string(p)}); err != nil {
		return 0, err
	}
	return len(p), nil
}

// wsSizeQueue adapts resize events read off the shell WebSocket into
// remotecommand.TerminalSizeQueue, which Exec's StreamWithContext polls
// to keep the remote PTY's size in sync with the browser's actual
// terminal panel.
type wsSizeQueue struct {
	ch chan remotecommand.TerminalSize
}

func (q *wsSizeQueue) Next() *remotecommand.TerminalSize {
	size, ok := <-q.ch
	if !ok {
		return nil
	}
	return &size
}
