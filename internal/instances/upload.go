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
var ErrUploadExists = fmt.Errorf("file already exists")
var ErrUploadReadOnly = fmt.Errorf("location is read-only")

const uploadFileScript = `set -eu
dir="${AGENTHIVE_UPLOADS_DIR:-}"
[ -n "$dir" ] || { echo 'UPLOADS_DIR_MISSING' >&2; exit 42; }
if [ "$dir" = /uploads ] && [ -d /uploads ]; then
  :
else
  [ "$dir" = "$3" ] || { echo 'UPLOADS_DIR_MISSING' >&2; exit 42; }
fi
mkdir -p "$dir"
tmp="$dir/.$1.partial"
trap 'rm -f "$tmp"' EXIT
cat > "$tmp"
actual=$(wc -c < "$tmp")
if [ "$actual" -ne "$2" ]; then rm -f "$tmp"; exit 43; fi
mv "$tmp" "$dir/$1"
printf '%s' "$dir"`

const uploadDestinationScript = `set -eu
root=$1; sub=$2; name=$3; overwrite=$4; size=$5
dir="$root${sub:+/$sub}"
mkdir -p "$dir"
dest="$dir/$name"
if [ -e "$dest" ] && [ "$overwrite" != true ]; then echo EXISTS >&2; exit 17; fi
tmp="$dir/.$name.partial"
trap 'rm -f "$tmp"' EXIT
cat > "$tmp"
actual=$(wc -c < "$tmp")
if [ "$actual" -ne "$size" ]; then rm -f "$tmp"; exit 43; fi
mv -f "$tmp" "$dest"`

// UploadFile writes a streamed upload into the instance's persistent Data volume.
func (p *Provisioner) UploadFile(ctx context.Context, target ShellTarget, fileName string, size int64, r io.Reader) (string, error) {
	name, err := generatedUploadName(fileName, time.Now().UTC())
	if err != nil {
		return "", err
	}
	uploadsDir := uploadsDirectory(target.AgentType)
	if uploadsDir == "" {
		return "", ErrUploadsUnavailable
	}
	var output strings.Builder
	if err := p.execNonInteractive(ctx, target, []string{"/bin/sh", "-c", uploadFileScript, "sh", name, fmt.Sprint(size), uploadsDir}, r, &output); err != nil {
		return "", classifyUploadExecError(err)
	}
	usedDir := output.String()
	if usedDir != uploadsDir && usedDir != "/uploads" {
		return "", ErrUploadsUnavailable
	}
	return usedDir + "/" + name, nil
}

func classifyUploadExecError(err error) error {
	if strings.Contains(err.Error(), "UPLOADS_DIR_MISSING") {
		return ErrUploadsUnavailable
	}
	var codeExit exec.ExitError
	if errors.As(err, &codeExit) && codeExit.ExitStatus() == 43 {
		return ErrUploadInterrupted
	}
	if strings.Contains(strings.ToLower(err.Error()), "no space left on device") {
		return ErrUploadDataFull
	}
	return err
}

func uploadsDirectory(agentType AgentType) string {
	switch agentType {
	case AgentClaude:
		return "/home/claude/.cache/agenthive-uploads"
	case AgentCodex:
		return "/home/codex/.cache/agenthive-uploads"
	case AgentOpenCode:
		return "/home/opencode/.local/share/opencode/agenthive-uploads"
	default:
		return ""
	}
}

// UploadFileTo writes a file beneath a resolved instance volume path. Callers
// must validate root and subpath before invoking this method.
func (p *Provisioner) UploadFileTo(ctx context.Context, target ShellTarget, root, subpath, name string, overwrite bool, size int64, r io.Reader) (string, error) {
	args := uploadDestinationCommand(root, subpath, name, overwrite, size)
	if err := p.execNonInteractive(ctx, target, args, r, io.Discard); err != nil {
		if strings.Contains(err.Error(), "UPLOADS_DIR_MISSING") {
			return "", ErrUploadsUnavailable
		}
		var codeExit exec.ExitError
		if errors.As(err, &codeExit) && codeExit.ExitStatus() == 43 {
			return "", ErrUploadInterrupted
		}
		if errors.As(err, &codeExit) && codeExit.ExitStatus() == 17 {
			return "", ErrUploadExists
		}
		if strings.Contains(err.Error(), "Read-only file system") || strings.Contains(err.Error(), "Permission denied") {
			return "", ErrUploadReadOnly
		}
		if strings.Contains(strings.ToLower(err.Error()), "no space left on device") {
			return "", ErrUploadDataFull
		}
		return "", err
	}
	return path.Join(root, subpath, name), nil
}

func uploadDestinationCommand(root, subpath, name string, overwrite bool, size int64) []string {
	flag := "false"
	if overwrite {
		flag = "true"
	}
	return []string{"/bin/sh", "-c", uploadDestinationScript, "sh", root, subpath, name, flag, fmt.Sprint(size)}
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
