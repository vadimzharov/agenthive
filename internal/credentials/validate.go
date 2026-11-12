package credentials

import (
	"errors"
	"fmt"
	"strings"

	"golang.org/x/crypto/ssh"
	"k8s.io/apimachinery/pkg/util/validation"
)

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

// ValidateSSHPrivateKey parses pemText the same way the real ssh client
// eventually will (the clone/push job's non-interactive `ssh` invocation --
// see charts/agenthive-instance/templates/clone-job.yaml), so a key that
// would fail there with a cryptic "Load key ...: error in libcrypto:
// unsupported" is instead caught here, at credential-save time, with the
// actual pasted text still on screen to fix -- not ~10-15s into an
// unrelated instance's Create that happens to attach this credential.
//
// The two causes that actually produce that error in practice: the key is
// passphrase-protected (fine for a human's own ~/.ssh, fatal for a job
// with no terminal to prompt for one), or the paste itself got mangled on
// the way into the textarea (a dropped line, doubled blank lines, CRLF
// line endings) -- both are distinguished below since the fix is
// different for each.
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
