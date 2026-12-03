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

func TestTTYDHookContainsOpenURLBridge(t *testing.T) {
	// The window.open stand-in is installed at the top of the hook, outside
	// the term-ready check, so it is in place before the first click.
	shimIdx := strings.Index(ttydHookScript, "window.open = function")
	if shimIdx < 0 {
		t.Fatal("terminal hook must replace window.open with an ah-open-url stand-in")
	}
	// The shim must post to the parent.
	postIdx := strings.Index(ttydHookScript[shimIdx:], `type: "ah-open-url"`)
	if postIdx < 0 {
		t.Fatal("window.open shim must post ah-open-url to the parent")
	}
	// OSC 8 linkHandler must be set so OSC 8 hyperlinks also go through the bridge.
	linkHandlerIdx := strings.Index(ttydHookScript, "term.options.linkHandler")
	if linkHandlerIdx < 0 {
		t.Fatal("terminal hook must set term.options.linkHandler for OSC 8 links")
	}
	// xterm.js ignores a bare function here: it calls linkHandler.activate.
	if !strings.HasPrefix(ttydHookScript[linkHandlerIdx:], "term.options.linkHandler = {") ||
		!strings.Contains(ttydHookScript[linkHandlerIdx:], "activate: function") {
		t.Fatal("term.options.linkHandler must be an ILinkHandler object with activate(), not a function")
	}
	linkHandlerPostIdx := strings.Index(ttydHookScript[linkHandlerIdx:], `type: "ah-open-url"`)
	if linkHandlerPostIdx < 0 {
		t.Fatal("linkHandler must post ah-open-url to the parent")
	}
}

func TestInjectIntoHTMLTTYDInjectsHookOnce(t *testing.T) {
	page := []byte("<html><head><script>var a=1;</script></head><body><script>ttyd()</script></body></html>")
	out := string(injectIntoHTML(page, ttydHookScript, false))
	if n := strings.Count(out, "ah-open-url"); n == 0 {
		t.Fatal("hook not injected")
	}
	if got, want := strings.Count(out, ttydHookScript), 1; got != want {
		t.Fatalf("hook injected %d times, want %d", got, want)
	}
	if !strings.HasSuffix(out, ttydHookScript+"</body></html>") {
		t.Fatal("hook must be injected right before </body>")
	}
}
