package instances

import (
	"bytes"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"io"
	"strings"
	"testing"
)

func TestKeepLastN(t *testing.T) {
	// Input shorter than cap: unchanged.
	short := "hello"
	out, err := keepLastN(strings.NewReader(short), 100)
	if err != nil {
		t.Fatalf("short input: %v", err)
	}
	if string(out) != short {
		t.Fatalf("short input: got %q, want %q", string(out), short)
	}

	// Input exactly the cap.
	exact := strings.Repeat("x", 64)
	out, err = keepLastN(strings.NewReader(exact), 64)
	if err != nil {
		t.Fatalf("exact input: %v", err)
	}
	if string(out) != exact {
		t.Fatalf("exact input: got %d bytes, want %d", len(out), 64)
	}

	// Input longer than cap: only last N bytes.
	long := "prefix" + strings.Repeat("x", 200)
	out, err = keepLastN(strings.NewReader(long), 100)
	if err != nil {
		t.Fatalf("long input: %v", err)
	}
	if len(out) != 100 {
		t.Fatalf("long input: got %d bytes, want 100", len(out))
	}
	if string(out) != strings.Repeat("x", 100) {
		t.Fatalf("long input: got %q, want 100 x's", string(out))
	}

	// Large input (300 KiB) with handoff frame at the end.
	body := []byte("# completed\noutcome: submitted")
	sum := sha256.Sum256(body)
	encoded := base64.StdEncoding.EncodeToString(body)
	frame := "AGENTHIVE-HANDOFF-BEGIN n1\n" + encoded + "\nAGENTHIVE-HANDOFF-END n1 " + hex.EncodeToString(sum[:])
	prefix := strings.Repeat(".", 300*1024) // 300 KiB of filler
	input := prefix + "\n" + frame

	out, err = keepLastN(strings.NewReader(input), taskLogCaptureCap)
	if err != nil {
		t.Fatalf("large input: %v", err)
	}
	result := StripANSI(string(out))
	clean, handoff := stripTaskHandoffFrame(result, 8192)
	if handoff.State != TaskHandoffSubmitted {
		t.Fatalf("large input: handoff state = %s, want submitted; clean output length = %d", handoff.State, len(clean))
	}
}

func TestKeepLastNEmpty(t *testing.T) {
	out, err := keepLastN(strings.NewReader(""), 100)
	if err != nil {
		t.Fatalf("empty input: %v", err)
	}
	if len(out) != 0 {
		t.Fatalf("empty input: got %d bytes, want 0", len(out))
	}
}

func TestKeepLastNZeroCap(t *testing.T) {
	out, err := keepLastN(strings.NewReader("hello"), 0)
	if err != nil {
		t.Fatalf("zero cap: %v", err)
	}
	if out != nil {
		t.Fatalf("zero cap: got %v, want nil", out)
	}
}

func TestKeepLastNReadPattern(t *testing.T) {
	// Verify that keepLastN handles data that spans multiple Read calls
	// by using a reader that returns data in small chunks.
	expected := strings.Repeat("abcde", 1000) // 5000 bytes
	chunked := &chunkedReader{src: strings.NewReader(expected), chunkSize: 7}
	out, err := keepLastN(chunked, 256)
	if err != nil {
		t.Fatalf("chunked reader: %v", err)
	}
	expectedTail := expected[len(expected)-256:]
	if string(out) != expectedTail {
		t.Fatalf("chunked reader: got %d bytes, first 20 = %q, want %q", len(out), string(out[:20]), expectedTail[:20])
	}
}

type chunkedReader struct {
	src       io.Reader
	chunkSize int
}

func (r *chunkedReader) Read(p []byte) (int, error) {
	max := len(p)
	if r.chunkSize < max {
		max = r.chunkSize
	}
	return r.src.Read(p[:max])
}
