package instances

import (
	"reflect"
	"testing"
	"time"
)

// The home folder fields and the last restart must survive the round trip
// through the AgentInstance resource (#1396, #1092).
func TestHomeFieldsAndLastRestartRoundTrip(t *testing.T) {
	code := 137
	in := StoredSpec{
		ID: "x7k2m9c4p1dz", Name: "home", AgentType: "claude",
		StorageHomeSize: "20Gi",
		KeepHomeFolders: []string{".config", ".foo/bar"},
		LastRestart:     &LastRestart{Reason: RestartReasonOOMKilled, Message: "out of memory", ExitCode: &code, At: time.Date(2026, 12, 31, 1, 2, 3, 0, time.UTC)},
	}
	out := crToSpec(specToCR(in, ""))
	if out.StorageHomeSize != in.StorageHomeSize || !reflect.DeepEqual(out.KeepHomeFolders, in.KeepHomeFolders) {
		t.Errorf("home fields = %q %v", out.StorageHomeSize, out.KeepHomeFolders)
	}
	if !reflect.DeepEqual(out.LastRestart, in.LastRestart) {
		t.Errorf("lastRestart = %+v, want %+v", out.LastRestart, in.LastRestart)
	}
}

func TestCopyRollbackSettingsRestoresHomeFields(t *testing.T) {
	dst := StoredSpec{StorageHomeSize: "5Gi", KeepHomeFolders: []string{".old"}}
	src := StoredSpec{KeepHomeFolders: []string{".config"}}
	copyRollbackSettings(&dst, src, &AgentRestorePlan{}, nil)
	if dst.StorageHomeSize != "" || !reflect.DeepEqual(dst.KeepHomeFolders, []string{".config"}) {
		t.Errorf("rollback gave %q %v", dst.StorageHomeSize, dst.KeepHomeFolders)
	}
}
