package instances

import "testing"

func TestAgentTaskLocksAreTryOnlyAndCleanedUp(t *testing.T) {
	p := &Provisioner{}
	release, ok := p.tryAgentTaskLock("one")
	if !ok {
		t.Fatal("first lock acquisition failed")
	}
	if _, ok := p.tryAgentTaskLock("one"); ok {
		t.Fatal("same-agent acquisition waited or succeeded")
	}
	otherRelease, ok := p.tryAgentTaskLock("two")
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

func TestAgentTaskLockReleaseCanBeDeferredAcrossPanic(t *testing.T) {
	p := &Provisioner{}
	func() {
		defer func() {
			if recover() == nil {
				t.Fatal("expected test panic")
			}
		}()
		release, ok := p.tryAgentTaskLock("panic-agent")
		if !ok {
			t.Fatal("lock acquisition failed")
		}
		defer release()
		panic("test panic")
	}()
	release, ok := p.tryAgentTaskLock("panic-agent")
	if !ok {
		t.Fatal("panic left agent task lock held")
	}
	release()
}
