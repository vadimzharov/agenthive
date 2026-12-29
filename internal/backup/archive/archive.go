// Package archive implements the file format shared by AgentHive's backups:
// the control-plane backup (#985) and the agent backup (#703).
//
// A backup is a tar stream, compressed with gzip and encrypted with age
// using a passphrase:
//
//	<name>.tar.gz.age
//	└── age, passphrase (scrypt)
//	    └── gzip
//	        └── tar
//	            ├── manifest.json   (always the first entry)
//	            └── ...             (kind-specific entries)
//
// Writing and reading both stream: nothing is held in memory beyond one tar
// header, the manifest and the buffers of gzip and age. age authenticates
// every chunk, so a changed or cut-off file fails to decrypt; the Reader
// checks the gzip trailer too, so a file cut after the last tar entry is
// still reported as damaged.
//
// See docs/design/backup-restore.md ("The archive", "Versions") and
// docs/design/agent-backup.md ("The file").
package archive

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strings"
	"time"

	"filippo.io/age"
)

const (
	// FormatVersion is the version of the container this package writes:
	// age, gzip, tar and the manifest. A Reader refuses a higher one.
	FormatVersion = 1
	// DataVersion is the version of the stored objects. It goes up when a
	// release changes stored data in a way that older releases can't read.
	// A Reader refuses a higher one.
	DataVersion = 1

	// WorkFactor is the scrypt work factor (log2 N) of new backups. 16 needs
	// 64 MiB per key derivation, which fits AgentHive's default memory limit.
	WorkFactor = 16
	// MaxWorkFactor is the highest scrypt work factor a Reader accepts, so a
	// crafted file can't make a key derivation exhaust the memory.
	MaxWorkFactor = 17
	// MinPassphraseLength is the shortest passphrase accepted, in characters.
	// The low work factor makes guessing cheaper, so passphrases must be long.
	MinPassphraseLength = 16

	// ManifestName is the name of the first entry of every archive.
	ManifestName = "manifest.json"
	// MaxManifestSize bounds the manifest on write and on read.
	MaxManifestSize = 256 << 10

	// KindControlPlane marks a backup of AgentHive's own configuration.
	KindControlPlane = "agenthive-control-plane"
	// KindAgent marks a backup of one agent.
	KindAgent = "agenthive-agent"
)

var (
	// ErrPassphraseTooShort is returned for a passphrase shorter than
	// MinPassphraseLength characters.
	ErrPassphraseTooShort = fmt.Errorf("the passphrase must have at least %d characters", MinPassphraseLength)
	// ErrWrongPassphrase is returned when the passphrase doesn't open the file.
	ErrWrongPassphrase = errors.New("wrong passphrase")
	// ErrWorkFactorTooHigh is returned for a file encrypted with a scrypt work
	// factor above MaxWorkFactor.
	ErrWorkFactorTooHigh = fmt.Errorf("the file's encryption cost is above the supported maximum (work factor %d)", MaxWorkFactor)
	// ErrNotAnArchive is returned for a file that isn't an AgentHive backup.
	ErrNotAnArchive = errors.New("not an AgentHive backup file")
	// ErrNewerFormat is returned for a file whose formatVersion is higher than
	// FormatVersion.
	ErrNewerFormat = errors.New("the backup was made by a newer AgentHive: its file format isn't supported")
	// ErrNewerData is returned for a file whose dataVersion is higher than
	// DataVersion.
	ErrNewerData = errors.New("the backup was made by a newer AgentHive: its data version isn't supported")
	// ErrDamaged is returned when the file is cut off or changed.
	ErrDamaged = errors.New("the backup file is damaged or incomplete")
)

// Manifest describes an archive. It is the first entry, manifest.json.
// Fields that apply to one kind only are left out of the JSON for the other.
type Manifest struct {
	Kind             string    `json:"kind"`
	FormatVersion    int       `json:"formatVersion"`
	DataVersion      int       `json:"dataVersion"`
	AgentHiveVersion string    `json:"agentHiveVersion,omitempty"`
	CreatedAt        time.Time `json:"createdAt"`

	// Control-plane backups (KindControlPlane).
	Namespace string `json:"namespace,omitempty"`
	Service   string `json:"service,omitempty"`
	AuthMode  string `json:"authMode,omitempty"`
	// LocalUsersSecret names the Secret with the local accounts when the
	// chart's auth.local.usersSecret isn't the default.
	LocalUsersSecret string         `json:"localUsersSecret,omitempty"`
	Includes         *Includes      `json:"includes,omitempty"`
	Counts           map[string]int `json:"counts,omitempty"`

	// Agent backups (KindAgent).
	Agent   *AgentRef             `json:"agent,omitempty"`
	Volumes map[string]VolumeInfo `json:"volumes,omitempty"`
	LeftOut []string              `json:"leftOut,omitempty"`

	// Warnings found while the backup was made, for example objects that no
	// registry entry covers or references that point nowhere.
	Warnings []string `json:"warnings"`
}

// Includes records the options a control-plane backup was made with.
type Includes struct {
	SecretValues bool `json:"secretValues"`
	SavedConfigs bool `json:"savedConfigs"`
	Chat         bool `json:"chat"`
}

// AgentRef identifies the agent in an agent backup.
type AgentRef struct {
	ID        string `json:"id"`
	Name      string `json:"name"`
	AgentType string `json:"agentType"`
}

// VolumeInfo describes one volume in an agent backup.
type VolumeInfo struct {
	// UsedBytes is the volume's usage measured before the copy.
	UsedBytes int64 `json:"usedBytes"`
	// Size is the volume's requested size, as a Kubernetes quantity.
	Size string `json:"size,omitempty"`
}

// CheckPassphrase reports whether p is long enough to protect a backup.
func CheckPassphrase(p string) error {
	if len([]rune(p)) < MinPassphraseLength {
		return ErrPassphraseTooShort
	}
	return nil
}

// keyDerivation allows one scrypt key derivation at a time in the process:
// each one needs up to 128 MiB at MaxWorkFactor. The lock is taken inside
// the recipient's Wrap and the identity's Unwrap, so it covers the key
// derivation only, never the I/O around it: a slow upload that is still
// sending its header doesn't hold up other backups.
var keyDerivation = make(chan struct{}, 1)

func lockKeyDerivation() func() {
	keyDerivation <- struct{}{}
	return func() { <-keyDerivation }
}

// lockedRecipient derives the key of a new file under keyDerivation.
type lockedRecipient struct{ r *age.ScryptRecipient }

func (l lockedRecipient) Wrap(fileKey []byte) ([]*age.Stanza, error) {
	defer lockKeyDerivation()()
	return l.r.Wrap(fileKey)
}

func (l lockedRecipient) WrapWithLabels(fileKey []byte) ([]*age.Stanza, []string, error) {
	defer lockKeyDerivation()()
	return l.r.WrapWithLabels(fileKey)
}

// lockedIdentity derives the key of a file being read under keyDerivation.
type lockedIdentity struct{ id *age.ScryptIdentity }

func (l lockedIdentity) Unwrap(stanzas []*age.Stanza) ([]byte, error) {
	defer lockKeyDerivation()()
	return l.id.Unwrap(stanzas)
}

// Writer writes an archive. Create it with NewWriter, add entries, and call
// Close: without Close the file is incomplete and won't decrypt.
type Writer struct {
	enc    io.WriteCloser
	gz     *gzip.Writer
	tw     *tar.Writer
	closed bool
}

// NewWriter starts an archive on w, encrypted with passphrase, and writes m
// as its first entry. FormatVersion and DataVersion are filled in when zero,
// and so is CreatedAt.
func NewWriter(w io.Writer, passphrase string, m Manifest) (*Writer, error) {
	if err := CheckPassphrase(passphrase); err != nil {
		return nil, err
	}
	if m.Kind != KindControlPlane && m.Kind != KindAgent {
		return nil, fmt.Errorf("unknown archive kind %q", m.Kind)
	}
	if m.FormatVersion == 0 {
		m.FormatVersion = FormatVersion
	}
	if m.DataVersion == 0 {
		m.DataVersion = DataVersion
	}
	if m.CreatedAt.IsZero() {
		m.CreatedAt = time.Now().UTC()
	}
	if m.Warnings == nil {
		m.Warnings = []string{}
	}
	manifest, err := json.MarshalIndent(m, "", "  ")
	if err != nil {
		return nil, fmt.Errorf("encode manifest: %w", err)
	}
	if len(manifest) > MaxManifestSize {
		return nil, fmt.Errorf("manifest is %d bytes, more than the limit of %d", len(manifest), MaxManifestSize)
	}

	recipient, err := age.NewScryptRecipient(passphrase)
	if err != nil {
		return nil, fmt.Errorf("passphrase: %w", err)
	}
	recipient.SetWorkFactor(WorkFactor)
	enc, err := age.Encrypt(w, lockedRecipient{recipient})
	if err != nil {
		return nil, fmt.Errorf("start encryption: %w", err)
	}
	gz := gzip.NewWriter(enc)
	aw := &Writer{enc: enc, gz: gz, tw: tar.NewWriter(gz)}
	hdr := &tar.Header{Name: ManifestName, Mode: 0o600, Size: int64(len(manifest)), Typeflag: tar.TypeReg, ModTime: m.CreatedAt}
	if err := aw.tw.WriteHeader(hdr); err != nil {
		return nil, fmt.Errorf("write manifest: %w", err)
	}
	if _, err := aw.tw.Write(manifest); err != nil {
		return nil, fmt.Errorf("write manifest: %w", err)
	}
	return aw, nil
}

// AddFile adds an entry with the header hdr and, for a regular file,
// hdr.Size bytes read from r. The name must pass ValidateEntry and can't be
// ManifestName.
func (w *Writer) AddFile(hdr *tar.Header, r io.Reader) error {
	if w.closed {
		return errors.New("archive writer is closed")
	}
	if hdr == nil {
		return errors.New("missing tar header")
	}
	if hdr.Name == ManifestName {
		return fmt.Errorf("%s is written by NewWriter only", ManifestName)
	}
	if err := ValidateEntry(hdr); err != nil {
		return err
	}
	if err := w.tw.WriteHeader(hdr); err != nil {
		return fmt.Errorf("write %s: %w", hdr.Name, err)
	}
	if hdr.Typeflag != tar.TypeReg || hdr.Size == 0 {
		return nil
	}
	if r == nil {
		return fmt.Errorf("write %s: no content for a %d-byte file", hdr.Name, hdr.Size)
	}
	n, err := io.Copy(w.tw, io.LimitReader(r, hdr.Size))
	if err != nil {
		return fmt.Errorf("write %s: %w", hdr.Name, err)
	}
	if n != hdr.Size {
		return fmt.Errorf("write %s: got %d of %d bytes", hdr.Name, n, hdr.Size)
	}
	return nil
}

// AddJSON adds a regular file named name with v encoded as JSON. Use it for
// small objects such as Kubernetes records.
func (w *Writer) AddJSON(name string, v any) error {
	b, err := json.Marshal(v)
	if err != nil {
		return fmt.Errorf("encode %s: %w", name, err)
	}
	hdr := &tar.Header{Name: name, Mode: 0o600, Size: int64(len(b)), Typeflag: tar.TypeReg, ModTime: time.Now().UTC()}
	return w.AddFile(hdr, bytes.NewReader(b))
}

// Close ends the tar stream, the gzip stream and the encryption. The file is
// complete only when Close returns nil. Close doesn't close the underlying
// writer.
func (w *Writer) Close() error {
	if w.closed {
		return nil
	}
	w.closed = true
	if err := w.tw.Close(); err != nil {
		return fmt.Errorf("finish tar: %w", err)
	}
	if err := w.gz.Close(); err != nil {
		return fmt.Errorf("finish gzip: %w", err)
	}
	if err := w.enc.Close(); err != nil {
		return fmt.Errorf("finish encryption: %w", err)
	}
	return nil
}

// Reader reads an archive: the manifest when it is opened, then the other
// entries with Next and Read, like tar.Reader.
type Reader struct {
	gz       *gzip.Reader
	tr       *tar.Reader
	manifest Manifest
	done     bool
}

// NewReader opens the archive in r with passphrase and reads its manifest.
// It refuses a file with a newer format or data version before returning,
// so the caller never sees an entry it can't understand.
func NewReader(r io.Reader, passphrase string) (*Reader, error) {
	identity, err := age.NewScryptIdentity(passphrase)
	if err != nil {
		return nil, ErrWrongPassphrase
	}
	identity.SetMaxWorkFactor(MaxWorkFactor)
	dec, err := age.Decrypt(r, lockedIdentity{identity})
	if err != nil {
		return nil, decryptError(err)
	}
	gz, err := gzip.NewReader(dec)
	if err != nil {
		return nil, readError(err)
	}
	ar := &Reader{gz: gz, tr: tar.NewReader(gz)}
	hdr, err := ar.tr.Next()
	if err != nil {
		return nil, readError(err)
	}
	if hdr.Name != ManifestName || hdr.Typeflag != tar.TypeReg {
		return nil, fmt.Errorf("%w: the first entry is %q, not %s", ErrNotAnArchive, hdr.Name, ManifestName)
	}
	if hdr.Size > MaxManifestSize {
		return nil, fmt.Errorf("%w: the manifest is larger than %d bytes", ErrNotAnArchive, MaxManifestSize)
	}
	raw, err := io.ReadAll(io.LimitReader(ar.tr, MaxManifestSize+1))
	if err != nil {
		return nil, readError(err)
	}
	if err := json.Unmarshal(raw, &ar.manifest); err != nil {
		return nil, fmt.Errorf("%w: the manifest isn't valid JSON", ErrNotAnArchive)
	}
	m := ar.manifest
	if m.Kind != KindControlPlane && m.Kind != KindAgent {
		return nil, fmt.Errorf("%w: unknown kind %q", ErrNotAnArchive, m.Kind)
	}
	if m.FormatVersion < 1 || m.DataVersion < 1 {
		return nil, fmt.Errorf("%w: the manifest has no format or data version", ErrNotAnArchive)
	}
	if m.FormatVersion > FormatVersion {
		return nil, fmt.Errorf("%w (file: %d, supported: %d)", ErrNewerFormat, m.FormatVersion, FormatVersion)
	}
	if m.DataVersion > DataVersion {
		return nil, fmt.Errorf("%w (file: %d, supported: %d)", ErrNewerData, m.DataVersion, DataVersion)
	}
	return ar, nil
}

// Manifest returns the archive's manifest.
func (r *Reader) Manifest() Manifest {
	return r.manifest
}

// Next advances to the next entry and returns its header. It returns io.EOF
// only after the whole file has been read and checked; a file that is cut
// off or changed returns ErrDamaged, never io.EOF. Every header has passed
// ValidateEntry.
func (r *Reader) Next() (*tar.Header, error) {
	if r.done {
		return nil, io.EOF
	}
	hdr, err := r.tr.Next()
	if err == io.EOF {
		// The tar stream has ended. Read to the end of the gzip stream, so
		// its checksum and age's last chunk are verified too: a file cut
		// just after the last tar block must not look complete.
		if _, err := io.Copy(io.Discard, r.gz); err != nil {
			return nil, readError(err)
		}
		r.done = true
		return nil, io.EOF
	}
	if err != nil {
		return nil, readError(err)
	}
	if hdr.Name == ManifestName {
		return nil, fmt.Errorf("%w: a second %s", ErrNotAnArchive, ManifestName)
	}
	if err := ValidateEntry(hdr); err != nil {
		return nil, err
	}
	return hdr, nil
}

// Read reads from the current entry.
func (r *Reader) Read(p []byte) (int, error) {
	n, err := r.tr.Read(p)
	if err != nil && err != io.EOF {
		return n, readError(err)
	}
	return n, err
}

// decryptError maps an error from age.Decrypt to this package's errors.
func decryptError(err error) error {
	msg := err.Error()
	switch {
	case strings.Contains(msg, "work factor too large"):
		return ErrWorkFactorTooHigh
	case strings.Contains(msg, "not passphrase-encrypted"):
		return fmt.Errorf("%w: it isn't encrypted with a passphrase", ErrNotAnArchive)
	case errors.Is(err, age.ErrIncorrectIdentity):
		return ErrWrongPassphrase
	case strings.Contains(msg, "work factor"):
		return fmt.Errorf("%w: invalid encryption parameters", ErrNotAnArchive)
	default:
		var noMatch *age.NoIdentityMatchError
		if errors.As(err, &noMatch) {
			return ErrWrongPassphrase
		}
		return fmt.Errorf("%w: %v", ErrNotAnArchive, err)
	}
}

// readError maps an error met while reading the decrypted stream: a gzip or
// tar header that doesn't parse means the file isn't a backup; anything else
// (a chunk that fails authentication, a cut-off stream, a bad checksum)
// means it is damaged.
func readError(err error) error {
	switch {
	case errors.Is(err, ErrDamaged), errors.Is(err, ErrNotAnArchive):
		return err
	case errors.Is(err, gzip.ErrHeader), errors.Is(err, tar.ErrHeader):
		return fmt.Errorf("%w: %v", ErrNotAnArchive, err)
	default:
		return fmt.Errorf("%w: %v", ErrDamaged, err)
	}
}
