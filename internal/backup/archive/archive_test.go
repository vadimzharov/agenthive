package archive

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"encoding/json"
	"errors"
	"io"
	"math/rand"
	"runtime"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"filippo.io/age"
)

const testPass = "correct horse battery staple 42"

type entry struct {
	hdr  tar.Header
	data string
}

func sampleEntries() []entry {
	return []entry{
		{tar.Header{Name: "objects/AgentInstance/abc123.json", Typeflag: tar.TypeReg, Mode: 0o600}, `{"spec":{"name":"api-dev"}}`},
		{tar.Header{Name: "volumes/workspace/", Typeflag: tar.TypeDir, Mode: 0o755}, ""},
		{tar.Header{Name: "volumes/workspace/src/main.go", Typeflag: tar.TypeReg, Mode: 0o644}, "package main\n"},
		{tar.Header{Name: "volumes/workspace/link", Typeflag: tar.TypeSymlink, Linkname: "src/main.go"}, ""},
		{tar.Header{Name: "volumes/workspace/hard", Typeflag: tar.TypeLink, Linkname: "volumes/workspace/src/main.go"}, ""},
		{tar.Header{Name: "volumes/workspace/empty", Typeflag: tar.TypeReg, Mode: 0o600}, ""},
	}
}

func writeArchive(t *testing.T, m Manifest, entries []entry) []byte {
	t.Helper()
	var buf bytes.Buffer
	w, err := NewWriter(&buf, testPass, m)
	if err != nil {
		t.Fatalf("NewWriter: %v", err)
	}
	for _, e := range entries {
		hdr := e.hdr
		hdr.Size = int64(len(e.data))
		if err := w.AddFile(&hdr, strings.NewReader(e.data)); err != nil {
			t.Fatalf("AddFile %s: %v", hdr.Name, err)
		}
	}
	if err := w.AddJSON("objects/ConfigMap/agent-settings.json", map[string]string{"a": "b"}); err != nil {
		t.Fatalf("AddJSON: %v", err)
	}
	if err := w.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
	return buf.Bytes()
}

// readAll opens and reads a whole archive, returning the first error met.
func readAll(data []byte, pass string) (Manifest, map[string]string, error) {
	r, err := NewReader(bytes.NewReader(data), pass)
	if err != nil {
		return Manifest{}, nil, err
	}
	got := map[string]string{}
	for {
		hdr, err := r.Next()
		if err == io.EOF {
			return r.Manifest(), got, nil
		}
		if err != nil {
			return r.Manifest(), got, err
		}
		b, err := io.ReadAll(r)
		if err != nil {
			return r.Manifest(), got, err
		}
		got[hdr.Name] = string(hdr.Typeflag) + ":" + hdr.Linkname + ":" + string(b)
	}
}

func TestRoundTrip(t *testing.T) {
	for _, m := range []Manifest{
		{
			Kind: KindControlPlane, AgentHiveVersion: "v0.9.0", Namespace: "agenthive", Service: "agenthive", AuthMode: "local",
			Includes: &Includes{SecretValues: true}, Counts: map[string]int{"AgentInstance": 1},
		},
		{
			Kind: KindAgent, AgentHiveVersion: "v0.9.0", Agent: &AgentRef{ID: "abc123", Name: "api-dev", AgentType: "claude"},
			Volumes: map[string]VolumeInfo{"workspace": {UsedBytes: 13, Size: "20Gi"}}, LeftOut: []string{"data"},
		},
	} {
		t.Run(m.Kind, func(t *testing.T) {
			data := writeArchive(t, m, sampleEntries())
			got, files, err := readAll(data, testPass)
			if err != nil {
				t.Fatalf("read: %v", err)
			}
			if got.Kind != m.Kind || got.FormatVersion != FormatVersion || got.DataVersion != DataVersion || got.CreatedAt.IsZero() {
				t.Fatalf("manifest = %+v", got)
			}
			if got.Warnings == nil {
				t.Fatalf("warnings must be an empty list, not null")
			}
			if m.Kind == KindAgent && (got.Agent == nil || got.Agent.Name != "api-dev" || got.Volumes["workspace"].UsedBytes != 13) {
				t.Fatalf("agent fields lost: %+v", got)
			}
			if m.Kind == KindControlPlane && (got.Includes == nil || !got.Includes.SecretValues || got.Counts["AgentInstance"] != 1) {
				t.Fatalf("control-plane fields lost: %+v", got)
			}
			want := map[string]string{
				"objects/AgentInstance/abc123.json":     "0::" + `{"spec":{"name":"api-dev"}}`,
				"volumes/workspace/":                    "5::",
				"volumes/workspace/src/main.go":         "0::package main\n",
				"volumes/workspace/link":                "2:src/main.go:",
				"volumes/workspace/hard":                "1:volumes/workspace/src/main.go:",
				"volumes/workspace/empty":               "0::",
				"objects/ConfigMap/agent-settings.json": "0::" + `{"a":"b"}`,
			}
			if len(files) != len(want) {
				t.Fatalf("got %d entries, want %d: %v", len(files), len(want), files)
			}
			for k, v := range want {
				if files[k] != v {
					t.Errorf("%s = %q, want %q", k, files[k], v)
				}
			}
		})
	}
}

func TestManifestIsFirstEntry(t *testing.T) {
	data := writeArchive(t, Manifest{Kind: KindAgent}, nil)
	id, _ := age.NewScryptIdentity(testPass)
	dec, err := age.Decrypt(bytes.NewReader(data), id)
	if err != nil {
		t.Fatal(err)
	}
	gz, err := gzip.NewReader(dec)
	if err != nil {
		t.Fatal(err)
	}
	hdr, err := tar.NewReader(gz).Next()
	if err != nil || hdr.Name != ManifestName {
		t.Fatalf("first entry = %v, %v", hdr, err)
	}
}

func TestPassphraseTooShort(t *testing.T) {
	_, err := NewWriter(io.Discard, "fifteen chars!!", Manifest{Kind: KindAgent})
	if !errors.Is(err, ErrPassphraseTooShort) {
		t.Fatalf("err = %v", err)
	}
	if err := CheckPassphrase("sixteen chars!!!"); err != nil {
		t.Fatalf("16 characters: %v", err)
	}
	if err := CheckPassphrase("ééééééééééééééé"); !errors.Is(err, ErrPassphraseTooShort) {
		t.Fatalf("15 multi-byte characters must be too short, got %v", err)
	}
}

func TestUnknownKindRefusedOnWrite(t *testing.T) {
	if _, err := NewWriter(io.Discard, testPass, Manifest{Kind: "other"}); err == nil {
		t.Fatal("unknown kind accepted")
	}
}

func TestWrongPassphrase(t *testing.T) {
	data := writeArchive(t, Manifest{Kind: KindAgent}, nil)
	_, err := NewReader(bytes.NewReader(data), "a different passphrase")
	if !errors.Is(err, ErrWrongPassphrase) {
		t.Fatalf("err = %v", err)
	}
	if strings.Contains(err.Error(), "scrypt") {
		t.Fatalf("error leaks details: %v", err)
	}
}

func TestTruncatedFileFails(t *testing.T) {
	data := writeArchive(t, Manifest{Kind: KindAgent}, sampleEntries())
	for _, cut := range []int{0, 10, 100, len(data) / 2, len(data) - 40, len(data) - 17, len(data) - 1} {
		_, _, err := readAll(data[:cut], testPass)
		if err == nil {
			t.Errorf("cut at %d of %d: read succeeded", cut, len(data))
		}
	}
}

// TestCutAfterTarEnd cuts a file whose plaintext ends just after the tar
// stream: tar alone would report a clean end, so the gzip trailer must be
// checked.
func TestCutAfterTarEnd(t *testing.T) {
	var plain bytes.Buffer
	gz := gzip.NewWriter(&plain)
	tw := tar.NewWriter(gz)
	m, _ := json.Marshal(Manifest{Kind: KindAgent, FormatVersion: 1, DataVersion: 1})
	_ = tw.WriteHeader(&tar.Header{Name: ManifestName, Typeflag: tar.TypeReg, Size: int64(len(m)), Mode: 0o600})
	_, _ = tw.Write(m)
	_ = tw.Close()
	_ = gz.Flush() // tar's end blocks are out, the gzip trailer is not
	data := encrypt(t, plain.Bytes(), WorkFactor)
	_, _, err := readAll(data, testPass)
	if !errors.Is(err, ErrDamaged) {
		t.Fatalf("err = %v, want ErrDamaged", err)
	}
}

func TestChangedByteFails(t *testing.T) {
	data := writeArchive(t, Manifest{Kind: KindAgent}, sampleEntries())
	for _, off := range []int{len(data) / 2, len(data) - 5} {
		changed := bytes.Clone(data)
		changed[off] ^= 0x01
		if _, _, err := readAll(changed, testPass); err == nil {
			t.Errorf("byte %d changed: read succeeded", off)
		}
	}
}

// encrypt wraps plaintext in age with the given work factor.
func encrypt(t *testing.T, plaintext []byte, workFactor int) []byte {
	t.Helper()
	r, err := age.NewScryptRecipient(testPass)
	if err != nil {
		t.Fatal(err)
	}
	r.SetWorkFactor(workFactor)
	var out bytes.Buffer
	w, err := age.Encrypt(&out, r)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := w.Write(plaintext); err != nil {
		t.Fatal(err)
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	return out.Bytes()
}

// rawArchive builds an archive by hand, so tests can make files this
// package would refuse to write.
func rawArchive(t *testing.T, workFactor int, first string, manifest any) []byte {
	t.Helper()
	m, err := json.Marshal(manifest)
	if err != nil {
		t.Fatal(err)
	}
	var plain bytes.Buffer
	gz := gzip.NewWriter(&plain)
	tw := tar.NewWriter(gz)
	if err := tw.WriteHeader(&tar.Header{Name: first, Typeflag: tar.TypeReg, Size: int64(len(m)), Mode: 0o600}); err != nil {
		t.Fatal(err)
	}
	if _, err := tw.Write(m); err != nil {
		t.Fatal(err)
	}
	if err := tw.Close(); err != nil {
		t.Fatal(err)
	}
	if err := gz.Close(); err != nil {
		t.Fatal(err)
	}
	return encrypt(t, plain.Bytes(), workFactor)
}

func TestWorkFactorTooHigh(t *testing.T) {
	data := rawArchive(t, MaxWorkFactor+1, ManifestName, Manifest{Kind: KindAgent, FormatVersion: 1, DataVersion: 1})
	start := time.Now()
	_, err := NewReader(bytes.NewReader(data), testPass)
	if !errors.Is(err, ErrWorkFactorTooHigh) {
		t.Fatalf("err = %v", err)
	}
	if time.Since(start) > 2*time.Second {
		t.Fatalf("refusal took %v: the key was derived before the check", time.Since(start))
	}
}

func TestWorkFactor17Accepted(t *testing.T) {
	if testing.Short() {
		t.Skip("derives a 128 MiB key")
	}
	data := rawArchive(t, MaxWorkFactor, ManifestName, Manifest{Kind: KindAgent, FormatVersion: 1, DataVersion: 1})
	if _, err := NewReader(bytes.NewReader(data), testPass); err != nil {
		t.Fatalf("err = %v", err)
	}
}

func TestVersionsAndManifestChecks(t *testing.T) {
	cases := []struct {
		name     string
		first    string
		manifest any
		want     error
	}{
		{"newer format", ManifestName, Manifest{Kind: KindAgent, FormatVersion: FormatVersion + 1, DataVersion: 1}, ErrNewerFormat},
		{"newer data", ManifestName, Manifest{Kind: KindControlPlane, FormatVersion: 1, DataVersion: DataVersion + 1}, ErrNewerData},
		{"no versions", ManifestName, Manifest{Kind: KindAgent}, ErrNotAnArchive},
		{"unknown kind", ManifestName, Manifest{Kind: "other", FormatVersion: 1, DataVersion: 1}, ErrNotAnArchive},
		{"manifest not first", "objects/x.json", Manifest{Kind: KindAgent, FormatVersion: 1, DataVersion: 1}, ErrNotAnArchive},
		{"manifest not JSON", ManifestName, "not an object", ErrNotAnArchive},
		{"manifest too large", ManifestName, map[string]string{"kind": KindAgent, "pad": strings.Repeat("x", MaxManifestSize)}, ErrNotAnArchive},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			_, err := NewReader(bytes.NewReader(rawArchive(t, 10, c.first, c.manifest)), testPass)
			if !errors.Is(err, c.want) {
				t.Fatalf("err = %v, want %v", err, c.want)
			}
		})
	}
}

func TestNotAnArchive(t *testing.T) {
	if _, err := NewReader(strings.NewReader("hello, this is not age"), testPass); !errors.Is(err, ErrNotAnArchive) {
		t.Fatalf("plain text: err = %v", err)
	}
	// age, but for a key, not a passphrase.
	id, err := age.GenerateX25519Identity()
	if err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	w, _ := age.Encrypt(&out, id.Recipient())
	_, _ = w.Write([]byte("x"))
	_ = w.Close()
	if _, err := NewReader(&out, testPass); !errors.Is(err, ErrNotAnArchive) {
		t.Fatalf("x25519 file: err = %v", err)
	}
	// age with a passphrase, but not gzip.
	if _, err := NewReader(bytes.NewReader(encrypt(t, []byte("this is plain text, not a gzip stream"), 10)), testPass); !errors.Is(err, ErrNotAnArchive) {
		t.Fatalf("not gzip: err = %v", err)
	}
}

func TestWriterRefusesBadEntries(t *testing.T) {
	w, err := NewWriter(io.Discard, testPass, Manifest{Kind: KindAgent})
	if err != nil {
		t.Fatal(err)
	}
	for _, hdr := range []tar.Header{
		{Name: ManifestName, Typeflag: tar.TypeReg},
		{Name: "../x", Typeflag: tar.TypeReg},
		{Name: "dev", Typeflag: tar.TypeChar},
	} {
		if err := w.AddFile(&hdr, nil); err == nil {
			t.Errorf("%s accepted", hdr.Name)
		}
	}
	if err := w.AddFile(&tar.Header{Name: "short", Typeflag: tar.TypeReg, Size: 10}, strings.NewReader("abc")); err == nil {
		t.Error("short content accepted")
	}
}

func TestReaderRefusesBadEntries(t *testing.T) {
	m, _ := json.Marshal(Manifest{Kind: KindAgent, FormatVersion: 1, DataVersion: 1})
	for _, bad := range []tar.Header{
		{Name: "../../etc/passwd", Typeflag: tar.TypeReg},
		{Name: "/etc/passwd", Typeflag: tar.TypeReg},
		{Name: "fifo", Typeflag: tar.TypeFifo},
		{Name: "h", Typeflag: tar.TypeLink, Linkname: "../outside"},
		{Name: ManifestName, Typeflag: tar.TypeReg},
	} {
		var plain bytes.Buffer
		gz := gzip.NewWriter(&plain)
		tw := tar.NewWriter(gz)
		_ = tw.WriteHeader(&tar.Header{Name: ManifestName, Typeflag: tar.TypeReg, Size: int64(len(m)), Mode: 0o600})
		_, _ = tw.Write(m)
		_ = tw.WriteHeader(&bad)
		_ = tw.Close()
		_ = gz.Close()
		_, _, err := readAll(encrypt(t, plain.Bytes(), 10), testPass)
		if !errors.Is(err, ErrNotAnArchive) {
			t.Errorf("%s: err = %v", bad.Name, err)
		}
	}
}

// TestLargeEntryStreams copies a 64 MiB entry through a pipe and checks that
// the heap doesn't grow with the entry.
func TestLargeEntryStreams(t *testing.T) {
	if testing.Short() {
		t.Skip("streams 64 MiB")
	}
	const size = 64 << 20
	pr, pw := io.Pipe()
	go func() {
		w, err := NewWriter(pw, testPass, Manifest{Kind: KindAgent})
		if err != nil {
			pw.CloseWithError(err)
			return
		}
		src := io.LimitReader(rand.New(rand.NewSource(1)), size)
		if err := w.AddFile(&tar.Header{Name: "volumes/data/big", Typeflag: tar.TypeReg, Size: size, Mode: 0o600}, src); err != nil {
			pw.CloseWithError(err)
			return
		}
		pw.CloseWithError(w.Close())
	}()
	r, err := NewReader(pr, testPass)
	if err != nil {
		t.Fatal(err)
	}
	// Both key derivations are done: measure from here.
	runtime.GC()
	var ms runtime.MemStats
	runtime.ReadMemStats(&ms)
	base := ms.HeapAlloc
	var peak atomic.Uint64
	stop := make(chan struct{})
	done := make(chan struct{})
	go func() {
		defer close(done)
		var s runtime.MemStats
		for {
			select {
			case <-stop:
				return
			case <-time.After(10 * time.Millisecond):
				runtime.ReadMemStats(&s)
				if s.HeapAlloc > peak.Load() {
					peak.Store(s.HeapAlloc)
				}
			}
		}
	}()
	hdr, err := r.Next()
	if err != nil {
		t.Fatal(err)
	}
	n, err := io.Copy(io.Discard, r)
	if err != nil || n != size || hdr.Size != size {
		t.Fatalf("copied %d of %d: %v", n, size, err)
	}
	if _, err := r.Next(); err != io.EOF {
		t.Fatalf("end: %v", err)
	}
	close(stop)
	<-done
	if p := peak.Load(); p > base && p-base > 24<<20 {
		t.Fatalf("heap grew by %d MiB while streaming a 64 MiB entry", (p-base)>>20)
	}
}

// TestStalledReaderDoesNotBlockWriter: a reader waiting for a slow upload's
// header must not hold the key-derivation lock.
func TestStalledReaderDoesNotBlockWriter(t *testing.T) {
	pr, pw := io.Pipe()
	defer pw.Close()
	go func() { _, _ = NewReader(pr, testPass) }()
	time.Sleep(50 * time.Millisecond)
	done := make(chan error, 1)
	go func() {
		_, err := NewWriter(io.Discard, testPass, Manifest{Kind: KindAgent})
		done <- err
	}()
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("NewWriter blocked behind a reader that is waiting for input")
	}
}
