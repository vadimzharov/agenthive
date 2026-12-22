package instances

import (
	"strings"

	"github.com/vadimzharov/agenthive/charts"
)

// taskHandoffWatcherScript is the single watcher source used by both task modes.
var taskHandoffWatcherScript = loadTaskHandoffWatcherScript()

func loadTaskHandoffWatcherScript() string {
	b, err := charts.AgentHiveInstanceFS.ReadFile("agenthive-instance/files/task-handoff-watcher.sh")
	if err != nil {
		panic(err)
	}
	return strings.TrimPrefix(string(b), "#!/bin/sh\n")
}
