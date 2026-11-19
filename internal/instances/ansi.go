package instances

import (
	"regexp"
	"strings"
)

// ansiRe matches ANSI escape sequences found in terminal output.
// CSI, OSC, charset selectors, and private parameters.
var ansiRe = regexp.MustCompile(
	"\x1b\\[[0-?]*[ -/]*[@-~]" + // CSI
		"|" +
		"\x1b\\].*?(\x07|\x1b\\\\)" + // OSC (BEL or ST terminator)
		"|" +
		"\x1b\\([a-zA-Z]", // charset selector
)

// StripANSI removes ANSI escape sequences from a terminal log so it
// displays cleanly as plain text. It also removes bare CR not followed
// by LF (spinner redraws).
func StripANSI(s string) string {
	s = stripBareCR(s)
	return ansiRe.ReplaceAllString(s, "")
}

// stripBareCR removes CR that is not followed by LF.
func stripBareCR(s string) string {
	var buf strings.Builder
	for i := 0; i < len(s); i++ {
		if s[i] == '\r' && i+1 < len(s) && s[i+1] == '\n' {
			buf.WriteByte('\r')
			buf.WriteByte('\n')
			i++ // skip the LF, we already wrote it
		} else if s[i] != '\r' {
			buf.WriteByte(s[i])
		}
	}
	return buf.String()
}
