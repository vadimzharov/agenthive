package apiserver

import (
	"os"
	"regexp"
	"testing"
)

// Every response that returns one agent goes through writeInstance. Otherwise
// surfaceAuthAvailable is silently false and the UI says that sign-in can't
// be used.
func TestInstanceResponsesUseWriteInstance(t *testing.T) {
	direct := regexp.MustCompile(`writeJSON\(w, .*, inst\)`)
	for _, file := range []string{"handlers.go", "instance_restore.go", "instance_rollback.go"} {
		data, err := os.ReadFile(file)
		if err != nil {
			t.Fatal(err)
		}
		if found := direct.FindString(string(data)); found != "" {
			t.Errorf("%s: use s.writeInstance instead of %s", file, found)
		}
	}
}
