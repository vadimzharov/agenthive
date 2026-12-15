package apiserver

import (
	"io"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

// flushCounter records what had been flushed at each Flush call.
type flushCounter struct {
	*httptest.ResponseRecorder
	flushedAt []string
}

type chunkObserver struct {
	http.ResponseWriter
	chunks  chan string
	flushes chan string
}

func (w chunkObserver) Write(p []byte) (int, error) {
	n, err := w.ResponseWriter.Write(p)
	if n > 0 {
		w.chunks <- string(p[:n])
	}
	return n, err
}

func (w chunkObserver) Flush() {
	if f, ok := w.ResponseWriter.(http.Flusher); ok {
		f.Flush()
	}
	w.flushes <- w.ResponseWriter.(*flushCounter).Body.String()
}

func (f *flushCounter) Flush() {
	f.flushedAt = append(f.flushedAt, f.Body.String())
	f.ResponseRecorder.Flush()
}

// A follower must receive each chunk as it arrives, not when the stream ends.
func TestCopyFlushingFlushesEachChunk(t *testing.T) {
	pr, pw := io.Pipe()
	rec := &flushCounter{ResponseRecorder: httptest.NewRecorder()}
	chunks := make(chan string, 2)
	flushes := make(chan string, 4)
	done := make(chan struct{})
	go func() {
		copyFlushing(chunkObserver{ResponseWriter: rec, chunks: chunks, flushes: flushes}, pr)
		close(done)
	}()
	<-flushes // initial flush before waiting for the first chunk
	_, _ = pw.Write([]byte("tick 1\n"))
	select {
	case got := <-chunks:
		if got != "tick 1\n" {
			t.Fatalf("first chunk = %q", got)
		}
	case <-time.After(time.Second):
		t.Fatal("first chunk was not written while the stream remained open")
	}
	select {
	case got := <-flushes:
		if got != "tick 1\n" {
			t.Fatalf("flushed body = %q", got)
		}
	case <-time.After(time.Second):
		t.Fatal("first chunk was not flushed while the stream remained open")
	}
	select {
	case <-done:
		t.Fatal("copy ended before the stream was closed")
	default:
	}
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
