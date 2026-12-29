package instances

import "strings"

// WakeCommandScript renders a definition wake command for /bin/sh -c.
// The command is trusted definition data; only the two documented variables
// are expanded at runtime, and all other arguments are quoted literally.
func WakeCommandScript(command []string, withMessage bool) string {
	if len(command) == 0 || command[0] == "" {
		return ""
	}
	args := make([]string, 0, len(command))
	for _, arg := range command {
		switch arg {
		case "$AGENTHIVE_WAKE_SESSION":
			args = append(args, `"$AGENTHIVE_WAKE_SESSION"`)
		case "$AGENTHIVE_WAKE_MESSAGE":
			if !withMessage {
				return ""
			}
			args = append(args, `"$AGENTHIVE_WAKE_MESSAGE"`)
		default:
			args = append(args, shellQuoteWakeArg(arg))
		}
	}
	script := "set -eu; "
	if withMessage {
		script += `AGENTHIVE_WAKE_MESSAGE=$(cat -- "$AGENTHIVE_WAKE_MESSAGE_FILE"; printf '__AGENTHIVE_WAKE_END__'); AGENTHIVE_WAKE_MESSAGE=${AGENTHIVE_WAKE_MESSAGE%__AGENTHIVE_WAKE_END__}; rm -f -- "$AGENTHIVE_WAKE_MESSAGE_FILE"; export AGENTHIVE_WAKE_MESSAGE; `
	}
	return script + "exec " + strings.Join(args, " ")
}

func shellQuoteWakeArg(arg string) string {
	return "'" + strings.ReplaceAll(arg, "'", "'\\''") + "'"
}
