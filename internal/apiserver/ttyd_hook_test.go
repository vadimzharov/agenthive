package apiserver

import (
	"strings"
	"testing"
)

func TestTTYDHookTrackedReleaseUsesOnlyTTYDDataEvent(t *testing.T) {
	release := strings.Index(ttydHookScript, `if (event.data.type === "ah-release" && pointerDown)`)
	if release < 0 {
		t.Fatal("terminal hook is missing the outside-release handler or tracking check")
	}
	tracking := strings.Index(ttydHookScript[release:], `var tracking = term.modes`)
	if tracking < 0 {
		t.Fatal("terminal hook is missing the outside-release handler or tracking check")
	}
	tracking += release
	dataEvent := strings.Index(ttydHookScript[tracking:], `term._core._onData.fire(event.data.sgr)`)
	if dataEvent < 0 {
		t.Fatal("tracked release must be sent through xterm's ttyd-bound data event")
	}
	dataEvent += tracking
	elseBranch := strings.Index(ttydHookScript[dataEvent:], `} else {`)
	if elseBranch < 0 {
		t.Fatal("synthetic mouseup must be reserved for mouse tracking off")
	}
	elseBranch += dataEvent
	syntheticMouseUp := strings.Index(ttydHookScript[elseBranch:], `document.dispatchEvent(new MouseEvent("mouseup"`)
	if syntheticMouseUp < 0 {
		t.Fatal("mouse tracking off must still finish xterm's local selection")
	}
	syntheticMouseUp += elseBranch
	if !(tracking < dataEvent && dataEvent < elseBranch && elseBranch < syntheticMouseUp) {
		t.Fatal("tracked SGR relay and local mouseup fallback are out of order")
	}
}
