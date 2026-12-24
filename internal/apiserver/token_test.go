package apiserver

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"
)

func TestTokenRoundTrip(t *testing.T) {
	key := []byte("test-key-must-be-32-bytes-long!!")
	token := MintProxyToken(key, "inst-abc123", "none:")
	claims, err := ValidateProxyToken(key, token)
	if err != nil {
		t.Fatalf("ValidateProxyToken: %v", err)
	}
	if claims.InstanceID != "inst-abc123" {
		t.Errorf("InstanceID = %q, want %q", claims.InstanceID, "inst-abc123")
	}
	if claims.Subject != "none:" {
		t.Errorf("Subject = %q, want %q", claims.Subject, "none:")
	}
}

func TestProxyTokenPartBinding(t *testing.T) {
	key := []byte("test-key-must-be-32-bytes-long!!")
	terminal := mintProxyToken(key, "inst-abc123", "none:", "", ProxyTokenLifetime, "terminal")
	claims, err := ValidateProxyToken(key, terminal)
	if err != nil || claims.Part != "terminal" {
		t.Fatalf("terminal token part = %q, err %v", claims.Part, err)
	}
	for _, path := range []string{"/api/instances/x/terminal/t/" + terminal, "/api/instances/x/browser/t/" + terminal} {
		want := "terminal"
		if strings.Contains(path, "/browser/") {
			want = "browser"
		}
		if got := proxyTokenPart(path); got != want {
			t.Errorf("proxyTokenPart(%q) = %q, want %q", path, got, want)
		}
	}
	if got := proxyTokenPart("/api/instances/x/terminal/"); got != "" {
		t.Errorf("non-token path part = %q, want empty", got)
	}
	if claims.Part == "" {
		t.Fatal("part-bound token has no part")
	}
	missing, err := ValidateProxyToken(key, MintProxyToken(key, "inst-abc123", "none:"))
	if err != nil || missing.Part != "" {
		t.Fatalf("legacy token part = %q, err %v", missing.Part, err)
	}
}

func TestCombinedAuthTokenLifetimeUsesSubject(t *testing.T) {
	key := []byte("test-key-must-be-32-bytes-long!!")
	for _, tc := range []struct {
		subject string
		local   bool
		want    time.Duration
	}{{"local:alice", true, ProxyTokenLifetime}, {"local:alice", false, ProxyTokenLifetimeProxyMode}, {"jwt:issuer#alice", true, ProxyTokenLifetimeProxyMode}} {
		token := mintTokenForIdentity(key, "oidc", "instance", tc.subject, "user", tc.local)
		claims, err := ValidateProxyToken(key, token)
		if err != nil {
			t.Fatal(err)
		}
		if got := time.Until(time.Unix(claims.Expiry, 0)); got < tc.want-time.Second || got > tc.want+time.Second {
			t.Errorf("subject %q/local %v token lifetime %s, want %s", tc.subject, tc.local, got, tc.want)
		}
	}
}

func TestTokenCompactJSON(t *testing.T) {
	// Verify the JSON payload uses compact field names (i, s, e).
	key := []byte("test-key-must-be-32-bytes-long!!")
	token := MintProxyToken(key, "inst-abc123", "none:")
	// The token is base64url(payload).base64url(mac).
	dotIdx := strings.Index(token, ".")
	if dotIdx < 0 {
		t.Fatal("token has no dot")
	}
	payloadB64 := token[:dotIdx]
	payload, err := base64.RawURLEncoding.DecodeString(payloadB64)
	if err != nil {
		t.Fatalf("decode payload: %v", err)
	}
	// The JSON should use compact keys: {"i":"...","s":"...","e":...}
	if !strings.Contains(string(payload), `"i"`) {
		t.Errorf("payload = %s, want compact key \"i\"", string(payload))
	}
	if !strings.Contains(string(payload), `"s"`) {
		t.Errorf("payload = %s, want compact key \"s\"", string(payload))
	}
	if !strings.Contains(string(payload), `"e"`) {
		t.Errorf("payload = %s, want compact key \"e\"", string(payload))
	}
	// Should NOT contain the long field names.
	if strings.Contains(string(payload), "InstanceID") {
		t.Error("payload should not contain long field name InstanceID")
	}
	if strings.Contains(string(payload), "Subject") {
		t.Error("payload should not contain long field name Subject")
	}
}

func TestTokenExpired(t *testing.T) {
	key := []byte("test-key-must-be-32-bytes-long!!")
	// Create a token with an already-expired expiry.
	claims := ProxyTokenClaims{
		InstanceID: "inst-abc123",
		Subject:    "none:",
		Expiry:     time.Now().Add(-1 * time.Hour).Unix(),
	}
	payload, _ := json.Marshal(claims)
	payloadB64 := base64.RawURLEncoding.EncodeToString(payload)
	mac := hmac.New(sha256.New, key)
	mac.Write([]byte(payloadB64))
	macB64 := base64.RawURLEncoding.EncodeToString(mac.Sum(nil))
	token := payloadB64 + "." + macB64

	_, err := ValidateProxyToken(key, token)
	if !errors.Is(err, ErrTokenExpired) {
		t.Errorf("ValidateProxyToken: %v, want ErrTokenExpired", err)
	}
}

func TestTokenTamperedMAC(t *testing.T) {
	key := []byte("test-key-must-be-32-bytes-long!!")
	token := MintProxyToken(key, "inst-abc123", "none:")
	// Tamper with the MAC.
	dotIdx := strings.Index(token, ".")
	if dotIdx < 0 {
		t.Fatal("token has no dot")
	}
	token = token[:dotIdx] + ".tampered"
	_, err := ValidateProxyToken(key, token)
	if err == nil {
		t.Error("ValidateProxyToken: want error for tampered MAC")
	}
}

func TestTokenWrongKey(t *testing.T) {
	key1 := []byte("test-key-must-be-32-bytes-long!!")
	key2 := []byte("different-key-32-bytes-long!!")
	token := MintProxyToken(key1, "inst-abc123", "none:")
	_, err := ValidateProxyToken(key2, token)
	if err == nil {
		t.Error("ValidateProxyToken: want error for wrong key")
	}
}

func TestTokenWrongInstance(t *testing.T) {
	key := []byte("test-key-must-be-32-bytes-long!!")
	token := MintProxyToken(key, "inst-abc123", "none:")
	claims, err := ValidateProxyToken(key, token)
	if err != nil {
		t.Fatalf("ValidateProxyToken: %v", err)
	}
	if TokenBoundToInstance(claims, "inst-other") {
		t.Error("TokenBoundToInstance: want false for wrong instance")
	}
	if !TokenBoundToInstance(claims, "inst-abc123") {
		t.Error("TokenBoundToInstance: want true for correct instance")
	}
}

func TestTokenInvalidFormat(t *testing.T) {
	key := []byte("test-key-must-be-32-bytes-long!!")
	_, err := ValidateProxyToken(key, "no-dot-here")
	if err == nil {
		t.Error("ValidateProxyToken: want error for missing dot")
	}
	_, err = ValidateProxyToken(key, "payload.invalid-base64!!!")
	if err == nil {
		t.Error("ValidateProxyToken: want error for invalid base64 MAC")
	}
}

func TestExtractTokenFromPath(t *testing.T) {
	tests := []struct {
		path      string
		wantToken string
		wantSub   string
		wantOK    bool
	}{
		{"/api/instances/foo/terminal/t/abc123/", "abc123", "/", true},
		{"/api/instances/foo/terminal/t/abc123/app/tokens", "abc123", "/app/tokens", true},
		{"/api/instances/foo/browser/t/xyz789/", "xyz789", "/", true},
		{"/api/instances/foo/browser/t/xyz789/app/ui.js", "xyz789", "/app/ui.js", true},
		{"/api/instances/foo/terminal/", "", "", false},
		{"/api/instances/foo/browser/", "", "", false},
	}
	for _, tt := range tests {
		token, sub, ok := ExtractTokenFromPath(tt.path)
		if ok != tt.wantOK {
			t.Errorf("ExtractTokenFromPath(%q): ok = %v, want %v", tt.path, ok, tt.wantOK)
		}
		if token != tt.wantToken {
			t.Errorf("ExtractTokenFromPath(%q): token = %q, want %q", tt.path, token, tt.wantToken)
		}
		if sub != tt.wantSub {
			t.Errorf("ExtractTokenFromPath(%q): sub = %q, want %q", tt.path, sub, tt.wantSub)
		}
	}
}

func TestProxyTokenRedirectPath(t *testing.T) {
	tests := []struct {
		bare  string
		token string
		want  string
	}{
		{"/api/instances/foo/terminal/", "abc123", "/api/instances/foo/terminal/t/abc123/"},
		{"/api/instances/foo/browser/", "xyz789", "/api/instances/foo/browser/t/xyz789/"},
		{"/api/instances/foo/shell", "", ""},
	}
	for _, tt := range tests {
		got := ProxyTokenRedirectPath(tt.bare, tt.token)
		if got != tt.want {
			t.Errorf("ProxyTokenRedirectPath(%q, %q) = %q, want %q", tt.bare, tt.token, got, tt.want)
		}
	}
}

func TestStripTokenFromPath(t *testing.T) {
	tests := []struct {
		path string
		want string
	}{
		{"/api/instances/foo/terminal/t/abc123/", "/api/instances/foo/terminal/"},
		{"/api/instances/foo/terminal/t/abc123/app/tokens", "/api/instances/foo/terminal/app/tokens"},
		{"/api/instances/foo/browser/t/xyz789/", "/api/instances/foo/browser/"},
		{"/api/instances/foo/browser/t/xyz789/app/ui.js", "/api/instances/foo/browser/app/ui.js"},
		{"/api/instances/foo/terminal/", "/api/instances/foo/terminal/"},
	}
	for _, tt := range tests {
		got := stripTokenFromPath(tt.path)
		if got != tt.want {
			t.Errorf("stripTokenFromPath(%q) = %q, want %q", tt.path, got, tt.want)
		}
	}
}
