package instances

import (
	"context"
	"testing"
	"time"
)

func TestAgentTaskLocksAreTryOnlyAndCleanedUp(t *testing.T) {
	p := &Provisioner{}
	release, ok := p.tryAgentReconcileLock("one")
	if !ok {
		t.Fatal("first lock acquisition failed")
	}
	if _, ok := p.tryAgentReconcileLock("one"); ok {
		t.Fatal("same-agent acquisition waited or succeeded")
	}
	otherRelease, ok := p.tryAgentReconcileLock("two")
	if !ok {
		t.Fatal("different-agent lock was blocked")
	}
	otherRelease()
	release()
	p.taskLocksMu.Lock()
	defer p.taskLocksMu.Unlock()
	if len(p.taskLocks) != 0 {
		t.Fatalf("lock map retained idle agents: %d", len(p.taskLocks))
	}
}

func TestAgentTaskStateLockHonorsContext(t *testing.T) {
	p := &Provisioner{}
	release, err := p.lockAgentTaskState(context.Background(), "state-agent")
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Millisecond)
	defer cancel()
	if _, err := p.lockAgentTaskState(ctx, "state-agent"); err != context.DeadlineExceeded {
		t.Fatalf("wait error = %v, want context deadline", err)
	}
	release()
	p.taskStateLocksMu.Lock()
	defer p.taskStateLocksMu.Unlock()
	if len(p.taskStateLocks) != 0 {
		t.Fatalf("state-lock map retained idle agents: %d", len(p.taskStateLocks))
	}
}

func TestAgentTaskLockReleaseCanBeDeferredAcrossPanic(t *testing.T) {
	p := &Provisioner{}
	func() {
		defer func() {
			if recover() == nil {
				t.Fatal("expected test panic")
			}
		}()
		release, ok := p.tryAgentReconcileLock("panic-agent")
		if !ok {
			t.Fatal("lock acquisition failed")
		}
		defer release()
		panic("test panic")
	}()
	release, ok := p.tryAgentReconcileLock("panic-agent")
	if !ok {
		t.Fatal("panic left agent task lock held")
	}
	release()
}
