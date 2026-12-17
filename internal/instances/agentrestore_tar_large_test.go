package instances

import (
	"archive/tar"
	"bytes"
	"testing"
	"time"
)

// A file of 8 GiB or more must carry its size in the tar header itself:
// BusyBox tar, which unpacks restores in most agent images, ignores the PAX
// size record.
func TestRestoreEntryFormatLargeFile(t *testing.T) {
	for _, tc := range []struct {
		size int64
		pax  bool
	}{{size: 1 << 20, pax: true}, {size: ustarMaxSize, pax: true}, {size: 10 << 30, pax: false}} {
		var buf bytes.Buffer
		tw := tar.NewWriter(&buf)
		hdr := &tar.Header{Name: "workspace/big", Typeflag: tar.TypeReg, Mode: 0o644, Size: tc.size, ModTime: time.Unix(1, 0), Format: restoreEntryFormat(tc.size)}
		if err := tw.WriteHeader(hdr); err != nil {
			t.Fatalf("size %d: %v", tc.size, err)
		}
		raw := buf.Bytes()
		if raw[156] == 'x' {
			t.Fatalf("size %d: a PAX extended header was written", tc.size)
		}
		base256 := raw[124]&0x80 != 0
		if tc.size > ustarMaxSize && !base256 {
			t.Errorf("size %d: the header's size field isn't base-256", tc.size)
		}
		if got := restoreEntryFormat(tc.size) == tar.FormatPAX; got != tc.pax {
			t.Errorf("size %d: PAX = %v, want %v", tc.size, got, tc.pax)
		}
	}
}
