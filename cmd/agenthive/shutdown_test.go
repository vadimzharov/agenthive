package main

import (
	"testing"
	"time"
)

func TestShutdownWaitsForTheManager(t *testing.T) {
	stopped := make(chan error, 1)
	returned := make(chan struct{})
	go func() {
		waitForManager(stopped, time.Minute)
		close(returned)
	}()
	select {
	case <-returned:
		t.Fatal("returned before the manager gave up the leader lock")
	case <-time.After(50 * time.Millisecond):
	}
	stopped <- nil
	select {
	case <-returned:
	case <-time.After(5 * time.Second):
		t.Fatal("still waiting after the manager stopped")
	}
}

func TestShutdownGivesUpOnAManagerThatHangs(t *testing.T) {
	started := time.Now()
	waitForManager(make(chan error), 20*time.Millisecond)
	if waited := time.Since(started); waited > 5*time.Second {
		t.Fatalf("waited %s", waited)
	}
}

// The pod gets 30 seconds to end (no terminationGracePeriodSeconds in the chart).
func TestShutdownFitsIntoTheGracePeriod(t *testing.T) {
	const webServers = 10 * time.Second
	if total := webServers + managerStopLimit + 2*time.Second; total >= 30*time.Second {
		t.Fatalf("shutdown may take %s", total)
	}
}
