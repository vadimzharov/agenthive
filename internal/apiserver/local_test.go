package apiserver

import (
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

	la := NewLocalAuthenticator(clientset, "test", "agenthive-local-users", []string{"admin"}, []byte("test-session-key-must-be-32-bytes!!"))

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
	la := NewLocalAuthenticator(clientset, "test", "agenthive-local-users", []string{"admin"}, []byte("test-session-key-must-be-32-bytes!!"))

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


