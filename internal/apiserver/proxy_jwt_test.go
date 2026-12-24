package apiserver

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"math/big"
	"net/http/httptest"
	"testing"
	"time"
)

func TestJWTAuthenticatorMissingHeader(t *testing.T) {
	auth := &JWTAuthenticator{
		header: "Authorization",
		issuer: "https://dex.test/dex",
	}

	req := httptest.NewRequest("GET", "/", nil)
	id, err := auth.Auth(req)
	if err == nil {
		t.Fatal("expected error for missing header")
	}
	if id.Subject != "" {
		t.Error("expected empty Subject on error")
	}
}

func TestGetStringClaim(t *testing.T) {
	claims := map[string]interface{}{
		"sub":   "test-user",
		"email": "test@example.com",
		"age":   float64(30),
	}

	if got := getStringClaim(claims, "sub"); got != "test-user" {
		t.Errorf("sub = %q, want \"test-user\"", got)
	}
	if got := getStringClaim(claims, "email"); got != "test@example.com" {
		t.Errorf("email = %q, want \"test@example.com\"", got)
	}
	if got := getStringClaim(claims, "missing"); got != "" {
		t.Errorf("missing = %q, want \"\"", got)
	}
}

func TestGetGroupsClaimArray(t *testing.T) {
	claims := map[string]interface{}{
		"groups": []interface{}{"admin", "users"},
	}
	groups := getGroupsClaim(claims, "groups")
	if len(groups) != 2 || groups[0] != "admin" || groups[1] != "users" {
		t.Errorf("Groups = %v, want [\"admin\", \"users\"]", groups)
	}
}

func TestGetGroupsClaimCommaSeparated(t *testing.T) {
	claims := map[string]interface{}{
		"groups": "admin,users,devs",
	}
	groups := getGroupsClaim(claims, "groups")
	if len(groups) != 3 {
		t.Fatalf("Groups = %v, want 3 entries", groups)
	}
	if groups[0] != "admin" || groups[1] != "users" || groups[2] != "devs" {
		t.Errorf("Groups = %v, want [\"admin\", \"users\", \"devs\"]", groups)
	}
}

func TestGetGroupsClaimSpaceSeparated(t *testing.T) {
	claims := map[string]interface{}{
		"groups": "admin users devs",
	}
	groups := getGroupsClaim(claims, "groups")
	if len(groups) != 3 {
		t.Fatalf("Groups = %v, want 3 entries", groups)
	}
}

func TestGetGroupsClaimSingleString(t *testing.T) {
	claims := map[string]interface{}{
		"groups": "admin",
	}
	groups := getGroupsClaim(claims, "groups")
	if len(groups) != 1 || groups[0] != "admin" {
		t.Errorf("Groups = %v, want [\"admin\"]", groups)
	}
}

func TestGetGroupsClaimNestedPath(t *testing.T) {
	claims := map[string]interface{}{
		"realm_access": map[string]interface{}{
			"roles": []interface{}{"hive-admins", "users"},
		},
	}
	groups := getGroupsClaim(claims, "realm_access.roles")
	if len(groups) != 2 {
		t.Fatalf("Groups = %v, want 2 entries", groups)
	}
	if groups[0] != "hive-admins" || groups[1] != "users" {
		t.Errorf("Groups = %v, want [\"hive-admins\", \"users\"]", groups)
	}
}

func TestResolveClaimPath(t *testing.T) {
	claims := map[string]interface{}{
		"sub": "test-user",
		"nested": map[string]interface{}{
			"deep": map[string]interface{}{
				"value": "found",
			},
		},
	}

	if val := resolveClaimPath(claims, "nested.deep.value"); val != "found" {
		t.Errorf("resolveClaimPath = %v, want \"found\"", val)
	}
	if val := resolveClaimPath(claims, "nonexistent"); val != nil {
		t.Errorf("resolveClaimPath = %v, want nil", val)
	}
	if val := resolveClaimPath(claims, "nested.deep.missing"); val != nil {
		t.Errorf("resolveClaimPath = %v, want nil", val)
	}
}

func TestExtractJWTTokenBearer(t *testing.T) {
	req := httptest.NewRequest("GET", "/", nil)
	req.Header.Set("Authorization", "Bearer eyJhbGciOiJSUzI1NiJ9.test.signature")
	token := extractJWTToken(req, "Authorization")
	if token != "eyJhbGciOiJSUzI1NiJ9.test.signature" {
		t.Errorf("token = %q, want stripped Bearer prefix", token)
	}
}

func TestExtractJWTTokenCustomHeader(t *testing.T) {
	req := httptest.NewRequest("GET", "/", nil)
	req.Header.Set("X-Pomerium-Jwt-Assertion", "raw-token-value")
	token := extractJWTToken(req, "X-Pomerium-Jwt-Assertion")
	if token != "raw-token-value" {
		t.Errorf("token = %q, want \"raw-token-value\"", token)
	}
}

func TestExtractJWTTokenMissing(t *testing.T) {
	req := httptest.NewRequest("GET", "/", nil)
	token := extractJWTToken(req, "Authorization")
	if token != "" {
		t.Errorf("token = %q, want \"\"", token)
	}
}

func TestComputeProxyRoleAdminGroup(t *testing.T) {
	role := computeProxyRole("user123", "user@example.com", []string{"hive-admins"}, []string{"hive-admins"}, nil)
	if role != "admin" {
		t.Errorf("role = %q, want \"admin\"", role)
	}
}

func TestComputeProxyRoleAdminUser(t *testing.T) {
	role := computeProxyRole("user123", "admin@example.com", nil, nil, []string{"admin@example.com"})
	if role != "admin" {
		t.Errorf("role = %q, want \"admin\"", role)
	}
}

func TestComputeProxyRoleAdminUserCaseInsensitive(t *testing.T) {
	role := computeProxyRole("user123", "Admin@Example.COM", nil, nil, []string{"admin@example.com"})
	if role != "admin" {
		t.Errorf("role = %q, want \"admin\"", role)
	}
}

func TestComputeProxyRoleUser(t *testing.T) {
	role := computeProxyRole("user123", "user@example.com", []string{"users"}, []string{"hive-admins"}, []string{"admin@example.com"})
	if role != "user" {
		t.Errorf("role = %q, want \"user\"", role)
	}
}

func TestComputeProxyRoleSubjectMatchAdminUser(t *testing.T) {
	// When email is empty, subject is checked against adminUsers.
	role := computeProxyRole("admin@example.com", "", nil, nil, []string{"admin@example.com"})
	if role != "admin" {
		t.Errorf("role = %q, want \"admin\"", role)
	}
}

func TestJWTAuthenticatorGetStrippedHeaders(t *testing.T) {
	auth := &JWTAuthenticator{
		header:         "X-Pomerium-Jwt-Assertion",
		strippedHeader: "x-pomerium-jwt-assertion",
	}
	headers := auth.GetStrippedHeaders()
	if len(headers) != 1 || headers[0] != "x-pomerium-jwt-assertion" {
		t.Errorf("GetStrippedHeaders = %v, want [\"x-pomerium-jwt-assertion\"]", headers)
	}
}

func TestProxyTokenWithRole(t *testing.T) {
	key := make([]byte, 32)
	rand.Read(key)

	token := MintProxyTokenWithRole(key, "inst-123", "jwt:https://dex#user1", "admin", ProxyTokenLifetimeProxyMode)
	claims, err := ValidateProxyToken(key, token)
	if err != nil {
		t.Fatalf("ValidateProxyToken: %v", err)
	}
	if claims.Subject != "jwt:https://dex#user1" {
		t.Errorf("Subject = %q, want \"jwt:https://dex#user1\"", claims.Subject)
	}
	if claims.Role != "admin" {
		t.Errorf("Role = %q, want \"admin\"", claims.Role)
	}
	if claims.InstanceID != "inst-123" {
		t.Errorf("InstanceID = %q, want \"inst-123\"", claims.InstanceID)
	}
	// Check expiry is ~1h from now.
	now := time.Now().Unix()
	if claims.Expiry < now+3500 || claims.Expiry > now+3700 {
		t.Errorf("Expiry = %d, want ~%d (1h from now)", claims.Expiry, now+3600)
	}
}

func TestProxyTokenWithoutRole(t *testing.T) {
	key := make([]byte, 32)
	rand.Read(key)

	token := MintProxyToken(key, "inst-123", "none:")
	claims, err := ValidateProxyToken(key, token)
	if err != nil {
		t.Fatalf("ValidateProxyToken: %v", err)
	}
	if claims.Role != "" {
		t.Errorf("Role = %q, want \"\"", claims.Role)
	}
	// Check expiry is ~12h from now.
	now := time.Now().Unix()
	if claims.Expiry < now+43000 || claims.Expiry > now+44000 {
		t.Errorf("Expiry = %d, want ~%d (12h from now)", claims.Expiry, now+43200)
	}
}

func TestMintTokenForModeProxy(t *testing.T) {
	key := make([]byte, 32)
	rand.Read(key)

	token := mintTokenForSurface(key, "proxy", "inst", "jwt:iss#sub", "admin", false, "")
	claims, err := ValidateProxyToken(key, token)
	if err != nil {
		t.Fatalf("ValidateProxyToken: %v", err)
	}
	if claims.Role != "admin" {
		t.Errorf("Role = %q, want \"admin\"", claims.Role)
	}
	// Should be ~1h
	now := time.Now().Unix()
	if claims.Expiry > now+4000 {
		t.Errorf("Expiry = %d, want ~1h from now", claims.Expiry)
	}
}

func TestMintTokenForModeNone(t *testing.T) {
	key := make([]byte, 32)
	rand.Read(key)

	token := mintTokenForSurface(key, "none", "inst", "none:", "admin", false, "")
	claims, err := ValidateProxyToken(key, token)
	if err != nil {
		t.Fatalf("ValidateProxyToken: %v", err)
	}
	if claims.Role != "" {
		t.Errorf("Role = %q, want \"\"", claims.Role)
	}
	// Should be ~12h
	now := time.Now().Unix()
	if claims.Expiry < now+43000 {
		t.Errorf("Expiry = %d, want ~12h from now", claims.Expiry)
	}
}

func TestProxyTokenTamperedRole(t *testing.T) {
	key := make([]byte, 32)
	rand.Read(key)

	token := MintProxyTokenWithRole(key, "inst", "jwt:iss#sub", "admin", ProxyTokenLifetimeProxyMode)
	// Tamper with the token by modifying a character.
	tampered := token[:len(token)/2] + "x" + token[len(token)/2+1:]
	_, err := ValidateProxyToken(key, tampered)
	if err == nil {
		t.Fatal("expected error for tampered token")
	}
}

// Helper to generate ECDSA-signed JWT for integration tests.
func generateTestJWT(t *testing.T, issuer, audience, sub, email, name string, groups []string, exp time.Time) (string, *ecdsa.PrivateKey) {
	t.Helper()

	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatalf("GenerateKey: %v", err)
	}

	claims := map[string]interface{}{
		"iss":    issuer,
		"aud":    audience,
		"sub":    sub,
		"exp":    exp.Unix(),
		"iat":    time.Now().Unix(),
		"email":  email,
		"name":   name,
		"groups": groups,
	}

	header := map[string]interface{}{
		"alg": "ES256",
		"typ": "JWT",
		"kid": "test-key",
	}

	headerB64 := base64.RawURLEncoding.EncodeToString(mustMarshalJSON(t, header))
	claimsB64 := base64.RawURLEncoding.EncodeToString(mustMarshalJSON(t, claims))

	signingInput := headerB64 + "." + claimsB64
	hash := sha256.Sum256([]byte(signingInput))
	r, s, err := ecdsa.Sign(rand.Reader, key, hash[:])
	if err != nil {
		t.Fatalf("Sign: %v", err)
	}

	sig := append(fixedSizeBytes(r, 32), fixedSizeBytes(s, 32)...)
	sigB64 := base64.RawURLEncoding.EncodeToString(sig)

	return signingInput + "." + sigB64, key
}

func mustMarshalJSON(t *testing.T, v interface{}) []byte {
	t.Helper()
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatalf("json.Marshal: %v", err)
	}
	return b
}

func fixedSizeBytes(b *big.Int, size int) []byte {
	bytes := b.Bytes()
	if len(bytes) >= size {
		return bytes[len(bytes)-size:]
	}
	padded := make([]byte, size)
	copy(padded[size-len(bytes):], bytes)
	return padded
}
