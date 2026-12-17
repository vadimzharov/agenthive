package backup

import (
	"crypto/sha256"
	"encoding/hex"
	"testing"
)

// TestTemplateNameClaimMatchesTheAPI pins the claim name to the formula the
// template API used before it moved here: a change would let a restored
// template and a new one share a name.
func TestTemplateNameClaimMatchesTheAPI(t *testing.T) {
	sum := sha256.Sum256([]byte("local:alice\x00my template"))
	want := "template-name-" + hex.EncodeToString(sum[:12])
	if got := TemplateNameClaim("local:alice", "  My Template "); got != want {
		t.Errorf("claim = %s, want %s", got, want)
	}
	if TemplateNameClaim("", "x") != TemplateNameClaim("none:", "x") {
		t.Error("an empty owner isn't treated as none:")
	}
}
