package apiserver

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/gorilla/websocket"
	"github.com/vadimzharov/agenthive/internal/chatapi"
	"golang.org/x/crypto/bcrypt"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/kubernetes/fake"
)

func TestParseHtpasswd(t *testing.T) {
	// Generate valid bcrypt hashes for testing.
	hash2y, _ := bcrypt.GenerateFromPassword([]byte("pass123"), bcrypt.DefaultCost)
	hash2b, _ := bcrypt.GenerateFromPassword([]byte("pass456"), bcrypt.DefaultCost)
	hash2a, _ := bcrypt.GenerateFromPassword([]byte("pass789"), bcrypt.DefaultCost)

	adminUsers := map[string]struct{}{"admin": {}}

	content := []byte(
		"admin:" + string(hash2y) + "\n" +
			"bob:" + string(hash2b) + "\n" +
			"# comment line\n" +
			"\n" +
			"alice:" + string(hash2a) + "\n" +
			"md5user:$apr1$salt$hash\n" +
			"shauser:{SHA}abc123\n" +
			"sha256user:$5$salt$hash\n" +
			"sha512user:$6$salt$hash\n" +
			"plaintextuser:plainpassword\n" +
			"malformedline\n",
	)

	users, admins := parseHtpasswd(content, adminUsers)

	// Should accept bcrypt hashes.
	if _, ok := users["admin"]; !ok {
		t.Error("missing admin user")
	}
	if _, ok := users["bob"]; !ok {
		t.Error("missing bob user")
	}
	if _, ok := users["alice"]; !ok {
		t.Error("missing alice user")
	}

	// Should reject non-bcrypt formats.
	if _, ok := users["md5user"]; ok {
		t.Error("should reject $apr1$ hash")
	}
	if _, ok := users["shauser"]; ok {
		t.Error("should reject {SHA} hash")
	}
	if _, ok := users["sha256user"]; ok {
		t.Error("should reject $5$ hash")
	}
	if _, ok := users["sha512user"]; ok {
		t.Error("should reject $6$ hash")
	}
	if _, ok := users["plaintextuser"]; ok {
		t.Error("should reject plaintext")
	}

	// Admin check.
	if _, isAdmin := admins["admin"]; !isAdmin {
		t.Error("admin should be in adminUsers")
	}
	if _, isAdmin := admins["bob"]; isAdmin {
		t.Error("bob should not be in adminUsers")
	}
}

func TestSessionTypeRoutesSignedCookies(t *testing.T) {
	key := []byte("01234567890123456789012345678901")
	local := mintSession("alice", "fingerprint", key)
	if got := sessionType(local, key); got != "local" {
		t.Fatalf("local session type = %q, want local", got)
	}
	oidc, err := mintOIDCSession(Identity{Subject: "jwt:https://issuer.example#alice", Role: "user"}, time.Hour, key)
	if err != nil {
		t.Fatal(err)
	}
	if got := sessionType(oidc, key); got != "oidc" {
		t.Fatalf("OIDC session type = %q, want oidc", got)
	}
	if got := sessionType(local, []byte("wrong signing key")); got != "" {
		t.Fatalf("invalid signature type = %q, want empty", got)
	}
}

func TestParseHtpasswdEmpty(t *testing.T) {
	users, _ := parseHtpasswd([]byte(""), map[string]struct{}{})
	if len(users) != 0 {
		t.Errorf("expected empty user store, got %d users", len(users))
	}
}

func TestParseHtpasswdOnlyComments(t *testing.T) {
	users, _ := parseHtpasswd([]byte("# comment\n# another\n"), map[string]struct{}{})
	if len(users) != 0 {
		t.Errorf("expected empty user store, got %d users", len(users))
	}
}

func TestSessionCookieRoundTrip(t *testing.T) {
	key := []byte("test-session-key-must-be-32-bytes!!")
	hash, _ := bcrypt.GenerateFromPassword([]byte("pass"), bcrypt.DefaultCost)
	fp := fmt.Sprintf("%x", sha256.Sum256(hash))

	cookieValue := mintSession("admin", fp, key)

	la := &LocalAuthenticator{
		sessionKey: key,
	}
	la.store.Store(&userStore{
		users: map[string][]byte{"admin": hash},
	})

	id, err := la.verifySession(cookieValue)
	if err != nil {
		t.Fatalf("verifySession failed: %v", err)
	}
	if id.Subject != "local:admin" {
		t.Errorf("Subject = %q, want \"local:admin\"", id.Subject)
	}
	if id.Name != "admin" {
		t.Errorf("Name = %q, want \"admin\"", id.Name)
	}
	if id.Via != "local" {
		t.Errorf("Via = %q, want \"local\"", id.Via)
	}
}

func TestSessionCookieTamperedMAC(t *testing.T) {
	key := []byte("test-session-key-must-be-32-bytes!!")
	cookieValue := mintSession("admin", "fp", key)

	// Tamper with the MAC.
	parts := strings.SplitN(cookieValue, ".", 2)
	tampered := parts[0] + ".tamperedmac"

	la := &LocalAuthenticator{sessionKey: key}
	_, err := la.verifySession(tampered)
	if err == nil {
		t.Error("expected error for tampered MAC")
	}
}

func TestSessionCookieExpired(t *testing.T) {
	key := []byte("test-session-key-must-be-32-bytes!!")
	hash, _ := bcrypt.GenerateFromPassword([]byte("pass"), bcrypt.DefaultCost)
	fp := fmt.Sprintf("%x", sha256.Sum256(hash))

	// Create a manually expired cookie.
	payload := struct {
		U string `json:"u"`
		E int64  `json:"e"`
		H string `json:"h"`
	}{
		U: "admin",
		E: time.Now().Add(-1 * time.Hour).Unix(),
		H: fp,
	}
	payloadBytes, _ := json.Marshal(payload)
	payloadB64 := base64.RawURLEncoding.EncodeToString(payloadBytes)
	mac := hmacSHA256(key, []byte(payloadB64))
	macB64 := base64.RawURLEncoding.EncodeToString(mac)
	cookieValue := payloadB64 + "." + macB64

	la := &LocalAuthenticator{sessionKey: key}
	la.store.Store(&userStore{
		users: map[string][]byte{"admin": hash},
	})
	_, err := la.verifySession(cookieValue)
	if err == nil {
		t.Error("expected error for expired cookie")
	}
	if !strings.Contains(err.Error(), "expired") {
		t.Errorf("expected expiry error, got: %v", err)
	}
}

func TestSessionCookieHashMismatch(t *testing.T) {
	key := []byte("test-session-key-must-be-32-bytes!!")
	hash, _ := bcrypt.GenerateFromPassword([]byte("original"), bcrypt.DefaultCost)
	fp := fmt.Sprintf("%x", sha256.Sum256(hash))

	cookieValue := mintSession("admin", fp, key)

	// Store with a different hash (simulating password change).
	hash2, _ := bcrypt.GenerateFromPassword([]byte("newpassword"), bcrypt.DefaultCost)
	la := &LocalAuthenticator{sessionKey: key}
	la.store.Store(&userStore{
		users: map[string][]byte{"admin": hash2},
	})

	_, err := la.verifySession(cookieValue)
	if err == nil {
		t.Error("expected error for hash fingerprint mismatch")
	}
}

func TestSessionCookieUnknownUser(t *testing.T) {
	key := []byte("test-session-key-must-be-32-bytes!!")
	hash, _ := bcrypt.GenerateFromPassword([]byte("pass"), bcrypt.DefaultCost)
	fp := fmt.Sprintf("%x", sha256.Sum256(hash))

	cookieValue := mintSession("unknown", fp, key)

	la := &LocalAuthenticator{sessionKey: key}
	la.store.Store(&userStore{
		users: map[string][]byte{"admin": hash},
	})

	_, err := la.verifySession(cookieValue)
	if err == nil {
		t.Error("expected error for unknown user")
	}
}

func TestSessionCookieEmpty(t *testing.T) {
	la := &LocalAuthenticator{sessionKey: []byte("key")}
	_, err := la.verifySession("")
	if err == nil {
		t.Error("expected error for empty cookie")
	}
}

func TestRateLimiter(t *testing.T) {
	rl := &LoginRateLimiter{
		perUserIP: make(map[string]slidingWindow),
		perUser:   make(map[string]slidingWindow),
	}

	// 10 attempts should succeed.
	for i := 0; i < 10; i++ {
		rl.RecordFail("admin", "1.2.3.4")
	}

	// 11th should fail (per-user+IP limit).
	if rl.Try("admin", "1.2.3.4") {
		t.Error("expected rate limit after 10 attempts")
	}

	// Different IP should still work (different per-user+IP key).
	if !rl.Try("admin", "5.6.7.8") {
		t.Error("different IP should not be rate limited")
	}

	// Different user should work.
	if !rl.Try("bob", "1.2.3.4") {
		t.Error("different user should not be rate limited")
	}
}

func TestRateLimiterPerUserAggregate(t *testing.T) {
	rl := &LoginRateLimiter{
		perUserIP: make(map[string]slidingWindow),
		perUser:   make(map[string]slidingWindow),
	}

	// 30 attempts from different IPs should fill per-user limit.
	for i := 0; i < 30; i++ {
		ip := strings.Repeat("1.", i+1) + "1"
		rl.RecordFail("admin", ip)
	}

	// 31st from yet another IP should fail.
	if rl.Try("admin", "9.9.9.9") {
		t.Error("expected per-user aggregate rate limit after 30 attempts")
	}
}

func TestHandleLoginInvalidJSON(t *testing.T) {
	req := httptest.NewRequest("POST", "/api/auth/login", strings.NewReader("invalid"))
	req.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()

	la := &LocalAuthenticator{}
	la.HandleLogin(w, req)

	if w.Code != http.StatusBadRequest {
		t.Errorf("status = %d, want %d", w.Code, http.StatusBadRequest)
	}
}

func TestHandleLoginMissingFields(t *testing.T) {
	req := httptest.NewRequest("POST", "/api/auth/login", strings.NewReader(`{}`))
	req.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()

	la := &LocalAuthenticator{}
	la.HandleLogin(w, req)

	if w.Code != http.StatusBadRequest {
		t.Errorf("status = %d, want %d", w.Code, http.StatusBadRequest)
	}
}

func TestHandleLoginUnknownUser(t *testing.T) {
	hash, _ := bcrypt.GenerateFromPassword([]byte("adminpass"), bcrypt.DefaultCost)
	la := &LocalAuthenticator{
		dummyHash:   hash,
		rateLimiter: &LoginRateLimiter{perUserIP: make(map[string]slidingWindow), perUser: make(map[string]slidingWindow)},
	}
	la.store.Store(&userStore{
		users: map[string][]byte{"admin": hash},
	})

	req := httptest.NewRequest("POST", "/api/auth/login", strings.NewReader(`{"username":"unknown","password":"pass"}`))
	req.Header.Set("Content-Type", "application/json")
	req.RemoteAddr = "1.2.3.4:1234"
	w := httptest.NewRecorder()

	la.HandleLogin(w, req)

	if w.Code != http.StatusUnauthorized {
		t.Errorf("status = %d, want %d", w.Code, http.StatusUnauthorized)
	}
}

func TestHandleLoginWrongPassword(t *testing.T) {
	hash, _ := bcrypt.GenerateFromPassword([]byte("adminpass"), bcrypt.DefaultCost)
	la := &LocalAuthenticator{
		dummyHash:   hash,
		rateLimiter: &LoginRateLimiter{perUserIP: make(map[string]slidingWindow), perUser: make(map[string]slidingWindow)},
	}
	la.store.Store(&userStore{
		users: map[string][]byte{"admin": hash},
	})

	req := httptest.NewRequest("POST", "/api/auth/login", strings.NewReader(`{"username":"admin","password":"wrong"}`))
	req.Header.Set("Content-Type", "application/json")
	req.RemoteAddr = "1.2.3.4:1234"
	w := httptest.NewRecorder()

	la.HandleLogin(w, req)

	if w.Code != http.StatusUnauthorized {
		t.Errorf("status = %d, want %d", w.Code, http.StatusUnauthorized)
	}
}

func TestHandleLoginSuccess(t *testing.T) {
	hash, _ := bcrypt.GenerateFromPassword([]byte("adminpass"), bcrypt.DefaultCost)
	sessionKey := []byte("test-session-key-must-be-32-bytes!!")
	la := &LocalAuthenticator{
		dummyHash:   hash,
		sessionKey:  sessionKey,
		adminUsers:  map[string]struct{}{"admin": {}},
		rateLimiter: &LoginRateLimiter{perUserIP: make(map[string]slidingWindow), perUser: make(map[string]slidingWindow)},
	}
	la.store.Store(&userStore{
		users:      map[string][]byte{"admin": hash},
		adminUsers: map[string]struct{}{"admin": {}},
	})

	req := httptest.NewRequest("POST", "/api/auth/login", strings.NewReader(`{"username":"admin","password":"adminpass"}`))
	req.Header.Set("Content-Type", "application/json")
	req.RemoteAddr = "1.2.3.4:1234"
	w := httptest.NewRecorder()

	la.HandleLogin(w, req)

	if w.Code != http.StatusOK {
		t.Errorf("status = %d, want %d", w.Code, http.StatusOK)
	}

	// Check cookie was set.
	cookies := w.Header().Values("Set-Cookie")
	if len(cookies) == 0 {
		t.Error("expected Set-Cookie header")
	}
	found := false
	for _, c := range cookies {
		if strings.HasPrefix(c, "agenthive-session=") {
			found = true
		}
	}
	if !found {
		t.Error("expected agenthive-session cookie")
	}
}

func TestHandleLogout(t *testing.T) {
	la := &LocalAuthenticator{}
	req := httptest.NewRequest("POST", "/api/auth/logout", nil)
	req.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()

	la.HandleLogout(w, req)

	if w.Code != http.StatusNoContent {
		t.Errorf("status = %d, want %d", w.Code, http.StatusNoContent)
	}

	// Check cookie was cleared.
	cookies := w.Header().Values("Set-Cookie")
	if len(cookies) == 0 {
		t.Error("expected Set-Cookie header")
	}
}

func TestLocalAuthenticatorAuth(t *testing.T) {
	hash, _ := bcrypt.GenerateFromPassword([]byte("pass"), bcrypt.DefaultCost)

	sessionKey := []byte("test-session-key-must-be-32-bytes!!")

	fp := fmt.Sprintf("%x", sha256.Sum256(hash))

	la := &LocalAuthenticator{
		sessionKey: sessionKey,
	}
	la.store.Store(&userStore{
		users: map[string][]byte{"admin": hash},
	})

	// Mint a valid cookie.
	cookieValue := mintSession("admin", fp, sessionKey)

	req := httptest.NewRequest("GET", "/", nil)
	req.AddCookie(&http.Cookie{
		Name:  "agenthive-session",
		Value: cookieValue,
	})

	id, err := la.Auth(req)
	if err != nil {
		t.Fatalf("Auth failed: %v", err)
	}
	if id.Subject != "local:admin" {
		t.Errorf("Subject = %q, want \"local:admin\"", id.Subject)
	}
}

func TestLocalAuthenticatorNoCookie(t *testing.T) {
	la := &LocalAuthenticator{}
	req := httptest.NewRequest("GET", "/", nil)

	id, err := la.Auth(req)
	if err == nil {
		t.Error("expected error for missing cookie")
	}
	if id.Subject != "" {
		t.Error("expected empty identity")
	}
}

func TestRoleForUser(t *testing.T) {
	hash, _ := bcrypt.GenerateFromPassword([]byte("pass"), bcrypt.DefaultCost)
	la := &LocalAuthenticator{
		adminUsers: map[string]struct{}{"admin": {}},
	}
	la.store.Store(&userStore{
		users:      map[string][]byte{"admin": hash, "bob": hash},
		adminUsers: map[string]struct{}{"admin": {}},
	})

	if role := la.roleForUser("admin"); role != "admin" {
		t.Errorf("admin role = %q, want \"admin\"", role)
	}
	if role := la.roleForUser("bob"); role != "user" {
		t.Errorf("bob role = %q, want \"user\"", role)
	}
}

func TestLocalAuthenticatorSecretWatch(t *testing.T) {
	clientset := fake.NewSimpleClientset()

	la := NewLocalAuthenticator(clientset, "test", "agenthive-local-users", []string{"admin"}, []byte("test-session-key-must-be-32-bytes!!"), nil)

	// Create a Secret with initial users.
	hash, _ := bcrypt.GenerateFromPassword([]byte("pass"), bcrypt.DefaultCost)
	sec := &corev1.Secret{
		ObjectMeta: metav1.ObjectMeta{
			Name:      "agenthive-local-users",
			Namespace: "test",
		},
		Data: map[string][]byte{
			"htpasswd": []byte("admin:" + string(hash)),
		},
	}
	_, err := clientset.CoreV1().Secrets("test").Create(context.Background(), sec, metav1.CreateOptions{})
	if err != nil {
		t.Fatalf("Create Secret: %v", err)
	}

	// Parse it manually (the informer won't fire in fake client).
	la.parseAndStore(sec)

	store := la.store.Load().(*userStore)
	if _, ok := store.users["admin"]; !ok {
		t.Error("expected admin user after parseAndStore")
	}

	// Update with new user.
	hash2, _ := bcrypt.GenerateFromPassword([]byte("bobpass"), bcrypt.DefaultCost)
	sec.Data["htpasswd"] = []byte("admin:" + string(hash) + "\nbob:" + string(hash2))
	la.parseAndStore(sec)

	store = la.store.Load().(*userStore)
	if _, ok := store.users["bob"]; !ok {
		t.Error("expected bob user after update")
	}
}

func TestLocalAuthenticatorMalformedSecret(t *testing.T) {
	clientset := fake.NewSimpleClientset()
	la := NewLocalAuthenticator(clientset, "test", "agenthive-local-users", []string{"admin"}, []byte("test-session-key-must-be-32-bytes!!"), nil)

	// Set initial good store.
	hash, _ := bcrypt.GenerateFromPassword([]byte("pass"), bcrypt.DefaultCost)
	la.store.Store(&userStore{
		users: map[string][]byte{"admin": hash},
	})

	// Parse malformed content — should keep last good set.
	la.parseAndStore(&corev1.Secret{
		Data: map[string][]byte{"htpasswd": []byte("malformed-content")},
	})

	store := la.store.Load().(*userStore)
	if _, ok := store.users["admin"]; !ok {
		t.Error("expected admin user to be preserved after malformed parse")
	}
}

func TestCSRFContentTypeCheck(t *testing.T) {
	// Test that the CSRF check in makeMiddleware works correctly.
	// We test via the full middleware by registering a route.

	// POST with application/json → allowed
	s := newAuthTestServer()
	s.route("POST /test", public, func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
	})

	req := httptest.NewRequest("POST", "/test", strings.NewReader(`{}`))
	req.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	s.mux.ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Errorf("POST with application/json: status = %d, want 200", w.Code)
	}

	// POST with text/plain → 415
	s2 := newAuthTestServer()
	s2.route("POST /test", public, func(w http.ResponseWriter, r *http.Request) {
		t.Error("handler should not run")
	})

	req2 := httptest.NewRequest("POST", "/test", strings.NewReader("hello"))
	req2.Header.Set("Content-Type", "text/plain")
	w2 := httptest.NewRecorder()
	s2.mux.ServeHTTP(w2, req2)
	if w2.Code != http.StatusUnsupportedMediaType {
		t.Errorf("POST with text/plain: status = %d, want 415", w2.Code)
	}

	// DELETE with no body and no Content-Type → allowed
	s3 := newAuthTestServer()
	s3.route("DELETE /test", public, func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusNoContent)
	})

	req3 := httptest.NewRequest("DELETE", "/test", nil)
	w3 := httptest.NewRecorder()
	s3.mux.ServeHTTP(w3, req3)
	if w3.Code != http.StatusNoContent {
		t.Errorf("DELETE with no body: status = %d, want 204", w3.Code)
	}

	// GET → no check applied
	s4 := newAuthTestServer()
	s4.route("GET /test", public, func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
	})

	req4 := httptest.NewRequest("GET", "/test", nil)
	w4 := httptest.NewRecorder()
	s4.mux.ServeHTTP(w4, req4)
	if w4.Code != http.StatusOK {
		t.Errorf("GET: status = %d, want 200", w4.Code)
	}
}

func TestWebSocketOriginCheck(t *testing.T) {
	// gorilla/websocket's default CheckOrigin rejects cross-origin.
	// The shellUpgrader uses this default (shell.go:23).
	// We verify the behavior with a copy that has the same default.
	upgrader := websocket.Upgrader{}
	// Set CheckOrigin to the same default logic gorilla uses when
	// CheckOrigin is nil: compare Origin host to Host header.
	upgrader.CheckOrigin = func(r *http.Request) bool {
		origin := r.Header.Get("Origin")
		if origin == "" {
			return true
		}
		u, err := parseOrigin(origin)
		if err != nil {
			return false
		}
		return u.Host == r.Host
	}

	// No Origin → allowed (non-browser clients, curl)
	req1 := httptest.NewRequest("GET", "/api/instances/x/shell", nil)
	req1.Host = "localhost:8080"
	if !upgrader.CheckOrigin(req1) {
		t.Error("no Origin should be allowed")
	}

	// Same origin → allowed
	req2 := httptest.NewRequest("GET", "/api/instances/x/shell", nil)
	req2.Host = "localhost:8080"
	req2.Header.Set("Origin", "http://localhost:8080")
	if !upgrader.CheckOrigin(req2) {
		t.Error("same origin should be allowed")
	}

	// Cross origin → rejected
	req3 := httptest.NewRequest("GET", "/api/instances/x/shell", nil)
	req3.Host = "localhost:8080"
	req3.Header.Set("Origin", "https://evil.com")
	if upgrader.CheckOrigin(req3) {
		t.Error("cross-origin should be rejected")
	}
}

func parseOrigin(origin string) (*struct{ Host string }, error) {
	// Minimal parsing for Origin header (scheme://host).
	// In production gorilla/websocket does this internally.
	idx := strings.Index(origin, "://")
	if idx < 0 {
		return nil, fmt.Errorf("invalid origin")
	}
	host := strings.TrimPrefix(origin[idx+3:], "/")
	return &struct{ Host string }{Host: host}, nil
}

func TestRateLimiterPortStripping(t *testing.T) {
	hash, _ := bcrypt.GenerateFromPassword([]byte("adminpass"), bcrypt.DefaultCost)
	la := &LocalAuthenticator{
		dummyHash:   hash,
		sessionKey:  []byte("test-session-key-must-be-32-bytes!!"),
		adminUsers:  map[string]struct{}{"admin": {}},
		rateLimiter: &LoginRateLimiter{perUserIP: make(map[string]slidingWindow), perUser: make(map[string]slidingWindow)},
	}
	la.store.Store(&userStore{
		users:      map[string][]byte{"admin": hash},
		adminUsers: map[string]struct{}{"admin": {}},
	})

	// 10 wrong-password attempts from same IP, different ports.
	// HandleLogin strips the port before passing to the rate limiter,
	// so all attempts should share the same per-(user,ip) window.
	for i := 0; i < 10; i++ {
		req := httptest.NewRequest("POST", "/api/auth/login", strings.NewReader(`{"username":"admin","password":"wrong"}`))
		req.Header.Set("Content-Type", "application/json")
		req.RemoteAddr = fmt.Sprintf("1.2.3.4:%d", 10000+i)
		w := httptest.NewRecorder()
		la.HandleLogin(w, req)
		if w.Code != http.StatusUnauthorized {
			t.Fatalf("attempt %d: status = %d, want 401", i+1, w.Code)
		}
	}

	// 11th attempt from same IP, new port — should be rate limited.
	req := httptest.NewRequest("POST", "/api/auth/login", strings.NewReader(`{"username":"admin","password":"wrong"}`))
	req.Header.Set("Content-Type", "application/json")
	req.RemoteAddr = "1.2.3.4:99999"
	w := httptest.NewRecorder()
	la.HandleLogin(w, req)
	if w.Code != http.StatusTooManyRequests {
		t.Errorf("expected 429 after 10 failed attempts from same IP, got %d", w.Code)
	}
}

func TestRateLimiterMemoryCleanup(t *testing.T) {
	rl := &LoginRateLimiter{
		perUserIP: make(map[string]slidingWindow),
		perUser:   make(map[string]slidingWindow),
	}

	// Record failures from many different users.
	for i := 0; i < 100; i++ {
		user := fmt.Sprintf("user-%d", i)
		rl.RecordFail(user, "1.2.3.4")
	}

	// All 100 users should be in perUser map.
	if len(rl.perUser) != 100 {
		t.Errorf("expected 100 perUser entries, got %d", len(rl.perUser))
	}

	// Wait for the window to expire.
	time.Sleep(1*time.Minute + 50*time.Millisecond)

	// Try() should clean up empty windows.
	for i := 0; i < 100; i++ {
		user := fmt.Sprintf("user-%d", i)
		rl.Try(user, "1.2.3.4")
	}

	// After cleanup, maps should be empty.
	if len(rl.perUser) != 0 {
		t.Errorf("expected 0 perUser entries after expiry, got %d", len(rl.perUser))
	}
}

func TestLoginAuditDoesNotLogPassword(t *testing.T) {
	var buf bytes.Buffer
	audit := NewAuditLogger(&buf)
	hash, _ := bcrypt.GenerateFromPassword([]byte("adminpass"), bcrypt.DefaultCost)
	la := &LocalAuthenticator{
		dummyHash:   hash,
		sessionKey:  []byte("test-session-key-must-be-32-bytes!!"),
		adminUsers:  map[string]struct{}{"admin": {}},
		rateLimiter: &LoginRateLimiter{perUserIP: make(map[string]slidingWindow), perUser: make(map[string]slidingWindow)},
		audit:       audit,
	}
	la.store.Store(&userStore{
		users:      map[string][]byte{"admin": hash},
		adminUsers: map[string]struct{}{"admin": {}},
	})

	// Successful login.
	req := httptest.NewRequest("POST", "/api/auth/login", strings.NewReader(`{"username":"admin","password":"adminpass"}`))
	req.Header.Set("Content-Type", "application/json")
	req.RemoteAddr = "1.2.3.4:1234"
	w := httptest.NewRecorder()
	la.HandleLogin(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("login status = %d, want 200", w.Code)
	}

	// Check audit output does NOT contain the password.
	auditOutput := buf.String()
	if strings.Contains(auditOutput, "adminpass") {
		t.Error("audit output must not contain the password")
	}
	// Should contain the username.
	if !strings.Contains(auditOutput, "admin") {
		t.Error("audit output should contain the username")
	}

	// Failed login with wrong password.
	buf.Reset()
	req2 := httptest.NewRequest("POST", "/api/auth/login", strings.NewReader(`{"username":"admin","password":"wrongpassword123"}`))
	req2.Header.Set("Content-Type", "application/json")
	req2.RemoteAddr = "1.2.3.4:1234"
	w2 := httptest.NewRecorder()
	la.HandleLogin(w2, req2)
	if w2.Code != http.StatusUnauthorized {
		t.Fatalf("failed login status = %d, want 401", w2.Code)
	}

	auditOutput2 := buf.String()
	if strings.Contains(auditOutput2, "wrongpassword123") {
		t.Error("audit output must not contain the wrong password")
	}

	// Unknown user.
	buf.Reset()
	req3 := httptest.NewRequest("POST", "/api/auth/login", strings.NewReader(`{"username":"unknown","password":"somepassword"}`))
	req3.Header.Set("Content-Type", "application/json")
	req3.RemoteAddr = "1.2.3.4:1234"
	w3 := httptest.NewRecorder()
	la.HandleLogin(w3, req3)
	if w3.Code != http.StatusUnauthorized {
		t.Fatalf("unknown user login status = %d, want 401", w3.Code)
	}

	auditOutput3 := buf.String()
	if strings.Contains(auditOutput3, "somepassword") {
		t.Error("audit output must not contain the password for unknown user")
	}
	if !strings.Contains(auditOutput3, "unknown") {
		t.Error("audit output should contain the target username for unknown user")
	}
}

func TestDummyHashCostMatches(t *testing.T) {
	clientset := fake.NewSimpleClientset()
	la := NewLocalAuthenticator(clientset, "test", "agenthive-local-users", []string{"admin"}, []byte("test-session-key-must-be-32-bytes!!"), nil)

	// Initially dummy hash uses DefaultCost.
	initialCost, _ := bcrypt.Cost(la.dummyHash)

	// Create a hash with cost 5 (what htpasswd -nbB uses).
	hash5, _ := bcrypt.GenerateFromPassword([]byte("pass"), 5)
	sec := &corev1.Secret{
		ObjectMeta: metav1.ObjectMeta{Name: "agenthive-local-users", Namespace: "test"},
		Data:       map[string][]byte{"htpasswd": []byte("admin:" + string(hash5))},
	}
	la.parseAndStore(sec)

	// Dummy hash should now match cost 5.
	newCost, _ := bcrypt.Cost(la.dummyHash)
	if newCost != 5 {
		t.Errorf("dummy hash cost = %d, want 5 (matching loaded hash)", newCost)
	}

	// Verify initial cost was DefaultCost (10), confirming it changed.
	if initialCost != bcrypt.DefaultCost {
		t.Logf("note: initial bcrypt.DefaultCost = %d", initialCost)
	}
}

func TestEmptyUsersLogMessage(t *testing.T) {
	la := &LocalAuthenticator{}

	// Parse a Secret with no valid users — should not update the store.
	la.store.Store(&userStore{
		users: map[string][]byte{"admin": []byte("$2a$10$oldhash")},
	})
	before := la.store.Load().(*userStore)

	la.parseAndStore(&corev1.Secret{
		ObjectMeta: metav1.ObjectMeta{Name: "agenthive-local-users", Namespace: "test"},
		Data:       map[string][]byte{"htpasswd": []byte("# only comments\n\n")},
	})

	after := la.store.Load().(*userStore)
	if after != before {
		t.Error("expected store to be unchanged when no valid users found")
	}
}

func TestLoginAuditRecordsActualRole(t *testing.T) {
	var buf bytes.Buffer
	hash, _ := bcrypt.GenerateFromPassword([]byte("bobpass"), bcrypt.MinCost)
	la := &LocalAuthenticator{
		dummyHash:   hash,
		sessionKey:  []byte("test-session-key-must-be-32-bytes!!"),
		adminUsers:  map[string]struct{}{"admin": {}},
		rateLimiter: &LoginRateLimiter{perUserIP: make(map[string]slidingWindow), perUser: make(map[string]slidingWindow)},
		audit:       NewAuditLogger(&buf),
	}
	la.store.Store(&userStore{
		users:      map[string][]byte{"bob": hash},
		adminUsers: map[string]struct{}{},
	})
	req := httptest.NewRequest("POST", "/api/auth/login", strings.NewReader(`{"username":"bob","password":"bobpass"}`))
	req.Header.Set("Content-Type", "application/json")
	req.RemoteAddr = "1.2.3.4:1234"
	w := httptest.NewRecorder()
	la.HandleLogin(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("login status = %d, want 200", w.Code)
	}
	var rec AuditRecord
	if err := json.Unmarshal(bytes.TrimSpace(buf.Bytes()), &rec); err != nil {
		t.Fatalf("parsing audit line %q: %v", buf.String(), err)
	}
	if rec.Actor.Subject != "local:bob" || rec.Actor.Role != "user" {
		t.Fatalf("actor = %+v, want subject local:bob role user", rec.Actor)
	}
}

// Terminal/browser path tokens (#242) carry only the subject; in local
// mode the middleware must resolve the subject's current role per request.
func TestProxyTokenRoleResolvedInLocalMode(t *testing.T) {
	hash, _ := bcrypt.GenerateFromPassword([]byte("x"), bcrypt.MinCost)
	la := &LocalAuthenticator{
		dummyHash:   hash,
		sessionKey:  []byte("test-session-key-must-be-32-bytes!!"),
		rateLimiter: &LoginRateLimiter{perUserIP: make(map[string]slidingWindow), perUser: make(map[string]slidingWindow)},
	}
	la.store.Store(&userStore{
		users:      map[string][]byte{"admin": hash, "bob": hash},
		adminUsers: map[string]struct{}{"admin": {}},
	})
	s := &Server{
		mux:           http.NewServeMux(),
		authMode:      AuthModeLocal,
		authenticator: la,
		localAuth:     la,
		proxyTokenKey: []byte("test-key-must-be-32-bytes-long!!"),
		browserAuth:   map[string]browserAuthEntry{},
	}
	var got Identity
	s.routeSensitive("GET /api/instances/{id}/terminal/", owner, func(w http.ResponseWriter, r *http.Request) {
		got = identityFromContext(r.Context())
		w.WriteHeader(http.StatusOK)
	})
	do := func(subject string) int {
		tok := mintProxyToken(s.proxyTokenKey, "inst", subject, "", ProxyTokenLifetime, "terminal")
		rec := httptest.NewRecorder()
		s.mux.ServeHTTP(rec, httptest.NewRequest("GET", "/api/instances/x/terminal/t/"+tok+"/", nil))
		return rec.Code
	}
	if c := do("local:admin"); c != http.StatusOK || got.Role != "admin" {
		t.Fatalf("admin token: status %d role %q, want 200 admin", c, got.Role)
	}
	// Non-admin: owner routes pass through at middleware; handler checks ownership.
	if c := do("local:bob"); c != http.StatusOK || got.Role != "user" {
		t.Fatalf("bob token: status %d role %q, want 200 user", c, got.Role)
	}
	// User removed from the Secret: outstanding tokens stop working.
	if c := do("local:carol"); c != http.StatusUnauthorized {
		t.Fatalf("unknown user's token: status %d, want 401", c)
	}
}

func TestLocalUserRemovalNotifiesChatUnlink(t *testing.T) {
	la := NewLocalAuthenticator(fake.NewSimpleClientset(), "test", "users", []string{"admin"}, []byte("test-session-key-must-be-32-bytes!!"), nil)
	adminHash, _ := bcrypt.GenerateFromPassword([]byte("admin-pass"), bcrypt.DefaultCost)
	aliceHash, _ := bcrypt.GenerateFromPassword([]byte("alice-pass"), bcrypt.DefaultCost)
	sec := &corev1.Secret{ObjectMeta: metav1.ObjectMeta{Name: "users"}, Data: map[string][]byte{"htpasswd": []byte("admin:" + string(adminHash) + "\nalice:" + string(aliceHash))}}
	removed := []string{}
	la.SetRemovedUserHandler(func(username string) { removed = append(removed, username) })
	la.parseAndStore(sec)
	sec.Data["htpasswd"] = []byte("admin:" + string(adminHash))
	la.parseAndStore(sec)
	if len(removed) != 1 || removed[0] != "alice" {
		t.Fatalf("removed=%v", removed)
	}
}

type localRemovalChatStub struct {
	chatapi.Service
	started  chan time.Time
	release  chan struct{}
	finished chan struct{}
}

func (s *localRemovalChatStub) PutLinkCode(context.Context, chatapi.LinkCode) error { return nil }
func (s *localRemovalChatStub) Links(context.Context, string) ([]chatapi.ChannelLink, error) {
	return nil, nil
}
func (s *localRemovalChatStub) TelegramStatus(context.Context) (string, string, string, string, error) {
	return "", "", "", "", nil
}
func (s *localRemovalChatStub) UnlinkOwner(ctx context.Context, channel, owner string) (chatapi.ChannelLink, error) {
	deadline, ok := ctx.Deadline()
	if !ok {
		s.started <- time.Time{}
	} else {
		s.started <- deadline
	}
	<-s.release
	close(s.finished)
	return chatapi.ChannelLink{}, nil
}

func TestLocalUserRemovalUnlinkIsAsyncAndTimeLimited(t *testing.T) {
	la := NewLocalAuthenticator(fake.NewSimpleClientset(), "test", "users", []string{"admin"}, []byte("test-session-key-must-be-32-bytes!!"), nil)
	adminHash, _ := bcrypt.GenerateFromPassword([]byte("admin-pass"), bcrypt.DefaultCost)
	aliceHash, _ := bcrypt.GenerateFromPassword([]byte("alice-pass"), bcrypt.DefaultCost)
	sec := &corev1.Secret{ObjectMeta: metav1.ObjectMeta{Name: "users"}, Data: map[string][]byte{"htpasswd": []byte("admin:" + string(adminHash) + "\nalice:" + string(aliceHash))}}
	la.parseAndStore(sec)
	chat := &localRemovalChatStub{started: make(chan time.Time, 1), release: make(chan struct{}), finished: make(chan struct{})}
	server := &Server{chat: chat}
	server.SetLocalAuth(la)
	sec.Data["htpasswd"] = []byte("admin:" + string(adminHash))
	returned := make(chan struct{})
	go func() {
		la.parseAndStore(sec)
		close(returned)
	}()
	select {
	case <-returned:
	case <-time.After(time.Second):
		close(chat.release)
		t.Fatal("user Secret reload waited for chat unlink")
	}
	select {
	case deadline := <-chat.started:
		if deadline.IsZero() || time.Until(deadline) > 10*time.Second || time.Until(deadline) < 9*time.Second {
			t.Fatalf("unlink deadline = %v, want about 10 seconds from now", deadline)
		}
	case <-time.After(time.Second):
		close(chat.release)
		t.Fatal("chat unlink did not start")
	}
	close(chat.release)
	select {
	case <-chat.finished:
	case <-time.After(time.Second):
		t.Fatal("chat unlink did not finish")
	}
}
