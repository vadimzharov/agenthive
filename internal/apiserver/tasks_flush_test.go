package apiserver

import (
	"io"
	"net/http/httptest"
	"testing"
)

// flushCounter records what had been flushed at each Flush call.
type flushCounter struct {
	*httptest.ResponseRecorder
	flushedAt []string
}

func (f *flushCounter) Flush() {
	f.flushedAt = append(f.flushedAt, f.Body.String())
	f.ResponseRecorder.Flush()
}

// A follower must receive each chunk as it arrives, not when the stream ends.
func TestCopyFlushingFlushesEachChunk(t *testing.T) {
	pr, pw := io.Pipe()
	rec := &flushCounter{ResponseRecorder: httptest.NewRecorder()}
	done := make(chan struct{})
	go func() { copyFlushing(rec, pr); close(done) }()
	_, _ = pw.Write([]byte("tick 1\n"))
	_, _ = pw.Write([]byte("tick 2\n"))
	_ = pw.Close()
	<-done
	if rec.Body.String() != "tick 1\ntick 2\n" {
		t.Fatalf("body = %q", rec.Body.String())
	}
	sawFirstAlone := false
	for _, s := range rec.flushedAt {
		if s == "tick 1\n" {
			sawFirstAlone = true
		}
	}
	if !sawFirstAlone {
		t.Fatalf("first chunk was not flushed on its own; flushes = %q", rec.flushedAt)
	}
}
