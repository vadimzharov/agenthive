package credentials

import (
	"encoding/base64"
	"errors"
	"fmt"
	"regexp"
	"strings"

	"golang.org/x/crypto/ssh"
	"k8s.io/apimachinery/pkg/util/validation"
)

var envKeyPattern = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*$`)
var fileNamePattern = regexp.MustCompile(`^[A-Za-z0-9._-]+$`)

const MaxFileCredentialBytes = 64 * 1024

func ValidateFileCredential(fileName, envVar, contentBase64 string) ([]byte, error) {
	if fileName == "" || fileName == "." || fileName == ".." || !fileNamePattern.MatchString(fileName) {
		return nil, fmt.Errorf("invalid fileName %q", fileName)
	}
	if envVar != "" {
		if !envKeyPattern.MatchString(envVar) {
			return nil, fmt.Errorf("invalid envVar %q", envVar)
		}
		if IsReservedEnvName(envVar) {
			return nil, fmt.Errorf("environment variable %q is managed by AgentHive", envVar)
		}
	}
	data, err := base64.StdEncoding.Strict().DecodeString(contentBase64)
	if err != nil {
		return nil, fmt.Errorf("contentBase64 must be valid base64")
	}
	if len(data) > MaxFileCredentialBytes {
		return nil, fmt.Errorf("file content exceeds %d bytes", MaxFileCredentialBytes)
	}
	return data, nil
}

var reservedEnvNames = map[string]struct{}{
	"HOME": {}, "PATH": {}, "TZ": {}, "AGENT_WORKDIR": {}, "GIT_CONFIG_GLOBAL": {}, "TERMINFO_DIRS": {},
	"GOPATH": {}, "GOMODCACHE": {}, "GOCACHE": {}, "NPM_CONFIG_CACHE": {},
}

func ReservedEnvNames() map[string]struct{} {
	out := make(map[string]struct{}, len(reservedEnvNames))
	for k := range reservedEnvNames {
		out[k] = struct{}{}
	}
	return out
}
func IsReservedEnvName(name string) bool {
	_, ok := reservedEnvNames[name]
	return ok || strings.HasPrefix(name, "AGENTHIVE_")
}

func ValidateEnvValues(values map[string]string) error {
	if len(values) == 0 {
		return fmt.Errorf("envValues must have at least one entry for an env credential")
	}
	for key := range values {
		if IsReservedEnvName(key) {
			return fmt.Errorf("environment variable %q is managed by AgentHive", key)
		}
		if !envKeyPattern.MatchString(key) {
			return fmt.Errorf("invalid env key %q", key)
		}
	}
	return nil
}

// ValidateName checks a credential name is safe to use as a Kubernetes
// object name component (it becomes part of both a ConfigMap and a Secret
// name -- see store.go/manager.go). Deliberately the same DNS-1123-label
// rule instances.ValidateName uses for instance names, duplicated rather
// than imported: these two packages have no real reason to depend on each
// other, and the rule itself is simple enough that copying it is cheaper
// than the coupling.
func ValidateName(name string) error {
	if strings.HasPrefix(name, "kube-") {
		return fmt.Errorf("names starting with \"kube-\" are reserved")
	}
	if errs := validation.IsDNS1123Label(name); len(errs) > 0 {
		return fmt.Errorf("invalid credential name %q: %s", name, strings.Join(errs, "; "))
	}
	return nil
}

// NormalizePastedSSHText repairs the specific corruption a terminal
// `cat`+copy-paste (or a paste through some editors) actually introduces
// into SSH key/known_hosts material -- confirmed by testing each mutation
// against the real OpenSSH build this project's clone/push job uses
// (golang.org/x/crypto/ssh's own parser, used below in
// ValidateSSHPrivateKey/ValidateSSHPublicKey, is more lenient than
// OpenSSH's C/libcrypto loader and accepts all of these untouched, which
// is exactly how a key can look "valid" here yet fail ~10-15s later with
// a cryptic "Load key ...: error in libcrypto: unsupported" in an
// unrelated instance's clone job):
//
//   - CRLF or bare-CR line endings (a terminal/OS doing line-ending
//     translation on the way through the clipboard)
//   - trailing whitespace on a line (some terminals pad a visually
//     wrapped line to the pane width before the next one starts, which a
//     selection can capture)
//   - a missing final newline (common when a terminal selection stops at
//     the last visible character instead of including its line ending)
//
// All three are always safe to repair for this format (PEM/OpenSSH key
// blocks and known_hosts/authorized_keys lines never depend on trailing
// whitespace or a specific line ending), so this fixes them silently
// rather than asking the admin to re-paste -- no normalization can save a
// key that's genuinely missing content or encrypted, which
// ValidateSSHPrivateKey below still catches on what's left after this.
func NormalizePastedSSHText(s string) string {
	s = strings.ReplaceAll(s, "\r\n", "\n")
	s = strings.ReplaceAll(s, "\r", "\n")
	lines := strings.Split(s, "\n")
	for i, line := range lines {
		lines[i] = strings.TrimRight(line, " \t")
	}
	s = strings.Join(lines, "\n")
	return strings.TrimRight(s, "\n") + "\n"
}

// ValidateSSHPrivateKey parses pemText (already run through
// NormalizePastedSSHText by the caller) the same way the real ssh client
// eventually will (the clone/push job's non-interactive `ssh` invocation
// -- see charts/agenthive-instance/templates/clone-job.yaml), so a key
// that would fail there is instead caught here, at credential-save time,
// with the actual pasted text still on screen to fix -- not ~10-15s into
// an unrelated instance's Create that happens to attach this credential.
//
// What normalization above can't fix and this still catches: the key is
// passphrase-protected (fine for a human's own ~/.ssh, fatal for a job
// with no terminal to prompt for one), or content was genuinely dropped
// or altered in the paste (not just whitespace/line-endings).
func ValidateSSHPrivateKey(pemText string) error {
	if _, err := ssh.ParsePrivateKey([]byte(pemText)); err != nil {
		var passphraseErr *ssh.PassphraseMissingError
		if errors.As(err, &passphraseErr) {
			return fmt.Errorf(`this private key is passphrase-protected -- the agent's non-interactive clone/push job has no terminal to be prompted for one, so this key will never work here. Generate a plain (no passphrase) deploy key instead, e.g. "ssh-keygen -t ed25519 -N ''"`)
		}
		return fmt.Errorf("doesn't parse as an SSH private key (%v) -- make sure the whole key was pasted, including the -----BEGIN/END----- lines, with nothing dropped or altered", err)
	}
	return nil
}

// ValidateSSHPublicKey is the same idea as ValidateSSHPrivateKey, for the
// companion public key -- optional, so only called when non-empty.
func ValidateSSHPublicKey(authorizedKeyText string) error {
	if _, _, _, _, err := ssh.ParseAuthorizedKey([]byte(authorizedKeyText)); err != nil {
		return fmt.Errorf("doesn't parse as an SSH public key (%v) -- make sure the whole line was pasted (type, key, and any trailing comment)", err)
	}
	return nil
}
