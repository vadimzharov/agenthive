package instances

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"io"
	"math/big"
	"path"
	"regexp"
	"strings"
	"time"

	"k8s.io/client-go/util/exec"
)

var ErrUploadsUnavailable = fmt.Errorf("uploads directory is missing; update the agent to enable uploads")
var ErrUploadDataFull = fmt.Errorf("instance Data volume is full")
var ErrUploadInterrupted = fmt.Errorf("upload interrupted")

// UploadFile writes a streamed upload into the instance's persistent Data volume.
func (p *Provisioner) UploadFile(ctx context.Context, target ShellTarget, fileName string, size int64, r io.Reader) (string, error) {
	name, err := generatedUploadName(fileName, time.Now().UTC())
	if err != nil {
		return "", err
	}
	script := `set -eu
test -d /uploads || { echo 'UPLOADS_DIR_MISSING' >&2; exit 42; }
tmp="/uploads/.$1.partial"
trap 'rm -f "$tmp"' EXIT
cat > "$tmp"
actual=$(wc -c < "$tmp")
if [ "$actual" -ne "$2" ]; then rm -f "$tmp"; exit 43; fi
mv "$tmp" "/uploads/$1"`
	if err := p.execNonInteractive(ctx, target, []string{"/bin/sh", "-c", script, "sh", name, fmt.Sprint(size)}, r, io.Discard); err != nil {
		if strings.Contains(err.Error(), "UPLOADS_DIR_MISSING") {
			return "", ErrUploadsUnavailable
		}
		var codeExit exec.ExitError
		if errors.As(err, &codeExit) && codeExit.ExitStatus() == 43 {
			return "", ErrUploadInterrupted
		}
		if strings.Contains(strings.ToLower(err.Error()), "no space left on device") {
			return "", ErrUploadDataFull
		}
		return "", err
	}
	return "/uploads/" + name, nil
}

var uploadInvalid = regexp.MustCompile(`[^A-Za-z0-9._-]+`)
var uploadUnderscores = regexp.MustCompile(`_+`)

// SanitizeUploadName makes a client filename safe to use as one path component.
func SanitizeUploadName(input string) string {
	base := path.Base(strings.ReplaceAll(input, "\\", "/"))
	base = uploadInvalid.ReplaceAllString(base, "_")
	base = uploadUnderscores.ReplaceAllString(base, "_")
	base = strings.TrimLeft(base, ".")
	if base == "" || base == "." || base == ".." {
		base = "file"
	}
	if len(base) > 80 {
		ext := path.Ext(base)
		if len(ext) >= 80 {
			ext = ""
		}
		base = base[:80-len(ext)] + ext
	}
	return base
}

func generatedUploadName(input string, now time.Time) (string, error) {
	var suffix strings.Builder
	for range 4 {
		n, err := rand.Int(rand.Reader, big.NewInt(int64(len(instanceIDAlphabet))))
		if err != nil {
			return "", fmt.Errorf("generate upload name: %w", err)
		}
		suffix.WriteByte(instanceIDAlphabet[n.Int64()])
	}
	return now.UTC().Format("20060102-150405") + "-" + suffix.String() + "-" + SanitizeUploadName(input), nil
}
