package apiserver

import (
	"context"
	"net/http/httptest"
	"testing"
	"time"
)

func TestParseReadWaitBounds(t *testing.T) {
	for _, tc := range []struct {
		query   string
		wantErr bool
	}{{"", false}, {"?wait=0", false}, {"?wait=300", false}, {"?wait=301", true}, {"?wait=abc", true}, {"?wait=-1", true}, {"?wait=1.5", true}} {
		_, err := parseReadWait(httptest.NewRequest("GET", "/?"+tc.query, nil))
		if (err != nil) != tc.wantErr {
			t.Errorf("query %q error=%v", tc.query, err)
		}
	}
}

func TestWaitLimiterReleasesAndCaps(t *testing.T) {
	var l waitLimiter
	releases := make([]func(), 0, 5)
	for range 5 {
		release, ok := l.acquire("key:k")
		if !ok {
			t.Fatal("first five waits rejected")
		}
		releases = append(releases, release)
	}
	if _, ok := l.acquire("key:k"); ok {
		t.Fatal("sixth wait accepted")
	}
	releases[0]()
	release, ok := l.acquire("key:k")
	if !ok {
		t.Fatal("slot not released")
	}
	release()
	for _, release := range releases[1:] {
		release()
	}
}

func TestWaitForReadTerminalAndDisconnect(t *testing.T) {
	changes := make(chan struct{}, 1)
	finished := false
	done := make(chan error, 1)
	go func() {
		done <- waitForRead(context.Background(), 1, changes, func() (bool, error) { return finished, nil })
	}()
	time.Sleep(10 * time.Millisecond)
	finished = true
	changes <- struct{}{}
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(time.Second):
		t.Fatal("terminal notification did not release wait")
	}
	ctx, cancel := context.WithCancel(context.Background())
	go func() { done <- waitForRead(ctx, 30, make(chan struct{}), func() (bool, error) { return false, nil }) }()
	cancel()
	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("disconnect did not release wait")
	}
}

func TestInstanceWaitHubUnsubscribes(t *testing.T) {
	var h instanceWaitHub
	ch, unsubscribe := h.subscribe("instance")
	unsubscribe()
	h.notify("instance")
	select {
	case <-ch:
		t.Fatal("unsubscribed listener received a notification")
	default:
	}
}
