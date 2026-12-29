package apiserver

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net"
	"net/http"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"golang.org/x/crypto/bcrypt"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/fields"
	"k8s.io/client-go/informers"
	"k8s.io/client-go/kubernetes"
	"k8s.io/client-go/tools/cache"
)

// LocalAuthenticator implements Authenticator for auth.mode=local.
// It reads user credentials from a Kubernetes Secret (htpasswd format,
// bcrypt only), validates session cookies, and handles login/logout.
type LocalAuthenticator struct {
	clientset          kubernetes.Interface
	namespace          string
	secretName         string
	adminUsers         map[string]struct{}
	sessionKey         []byte
	store              atomic.Value // *userStore
	dummyHash          []byte       // bcrypt hash for constant-time comparison (cost matches loaded hashes); guarded by dummyMu
	dummyMu            sync.RWMutex // the Secret watch rewrites dummyHash while login handlers read it
	rateLimiter        *LoginRateLimiter
	stopCh             chan struct{}
	audit              *AuditLogger
	removedMu          sync.RWMutex
	removedUserHandler func(string)
}

// userStore holds the parsed user data, swapped atomically on Secret updates.
type userStore struct {
	users      map[string][]byte // username → bcrypt hash
	adminUsers map[string]struct{}
}

// LoginRateLimiter tracks failed login attempts per (username, clientIP)
// and per username (cross-client), using sliding window counters.
// Memory is bounded: keys with empty windows are deleted, and a periodic
// sweep caps total entries at maxRateLimiterKeys.
type LoginRateLimiter struct {
	mu        sync.Mutex
	perUserIP map[string]slidingWindow // "username|ip" → window
	perUser   map[string]slidingWindow // "username" → window
}

const maxRateLimiterKeys = 10000

type slidingWindow struct {
	timestamps []time.Time
}

// NewLocalAuthenticator creates a new LocalAuthenticator.
func NewLocalAuthenticator(
	clientset kubernetes.Interface,
	namespace, secretName string,
	adminUsers []string,
	sessionKey []byte,
	audit *AuditLogger,
) *LocalAuthenticator {
	adminMap := make(map[string]struct{}, len(adminUsers))
	for _, u := range adminUsers {
		adminMap[u] = struct{}{}
	}

	// Generate a dummy bcrypt hash for constant-time comparison of unknown users.
	// Uses DefaultCost initially; will be regenerated to match loaded hashes
	// in parseAndStore so the dummy takes the same time as a real comparison
	// (prevents a timing-based username oracle).
	dummyHash, _ := bcrypt.GenerateFromPassword([]byte("dummy"), bcrypt.DefaultCost)

	la := &LocalAuthenticator{
		clientset:  clientset,
		namespace:  namespace,
		secretName: secretName,
		adminUsers: adminMap,
		sessionKey: sessionKey,
		dummyHash:  dummyHash,
		rateLimiter: &LoginRateLimiter{
			perUserIP: make(map[string]slidingWindow),
			perUser:   make(map[string]slidingWindow),
		},
		stopCh: make(chan struct{}),
		audit:  audit,
	}

	// Initialize with empty store.
	la.store.Store(&userStore{
		users:      make(map[string][]byte),
		adminUsers: make(map[string]struct{}),
	})

	return la
}

// Start begins watching the users Secret for changes.
func (la *LocalAuthenticator) Start(ctx context.Context) {
	factory := informers.NewSharedInformerFactoryWithOptions(
		la.clientset,
		0, // default resync
		informers.WithNamespace(la.namespace),
		informers.WithTweakListOptions(func(opts *metav1.ListOptions) {
			opts.FieldSelector = fields.OneTermEqualSelector("metadata.name", la.secretName).String()
		}),
	)

	informer := factory.Core().V1().Secrets().Informer()

	informer.AddEventHandler(cache.ResourceEventHandlerFuncs{
		AddFunc: func(obj interface{}) {
			if sec, ok := obj.(*corev1.Secret); ok {
				la.parseAndStore(sec)
			}
		},
		UpdateFunc: func(oldObj, newObj interface{}) {
			if sec, ok := newObj.(*corev1.Secret); ok {
				la.parseAndStore(sec)
			}
		},
		DeleteFunc: func(obj interface{}) {
			log.Printf("[local-auth] users Secret %q deleted, keeping last good set of users", la.secretName)
		},
	})

	go informer.Run(la.stopCh)
}

// Stop stops the Secret watch.
func (la *LocalAuthenticator) Stop() {
	close(la.stopCh)
}

func (la *LocalAuthenticator) parseAndStore(sec *corev1.Secret) {
	content := sec.Data["htpasswd"]
	if len(content) == 0 {
		log.Printf("[local-auth] users Secret %q has no \"htpasswd\" key", sec.Name)
		return
	}

	users, adminUsers := parseHtpasswd(content, la.adminUsers)
	if len(users) == 0 {
		log.Printf("[local-auth] users Secret %q: no valid users found — nobody can log in until the Secret has a bcrypt line", sec.Name)
		return
	}

	// Regenerate dummy hash to match the cost of the first loaded hash,
	// so constant-time comparison for unknown users takes the same time
	// as a real comparison (prevents a timing-based username oracle).
	for _, h := range users {
		cost, err := bcrypt.Cost(h)
		if err == nil && cost > 0 {
			dummy, err := bcrypt.GenerateFromPassword([]byte("dummy"), cost)
			if err == nil {
				la.dummyMu.Lock()
				la.dummyHash = dummy
				la.dummyMu.Unlock()
			}
			break
		}
	}

	previous := la.store.Load().(*userStore)
	la.store.Store(&userStore{users: users, adminUsers: adminUsers})
	la.removedMu.RLock()
	handler := la.removedUserHandler
	la.removedMu.RUnlock()
	if handler != nil {
		for username := range previous.users {
			if _, exists := users[username]; !exists {
				handler(username)
			}
		}
	}
	log.Printf("[local-auth] loaded %d user(s) from Secret %q", len(users), sec.Name)
}

// SetRemovedUserHandler is called when a valid users Secret removes an account.
func (la *LocalAuthenticator) SetRemovedUserHandler(handler func(string)) {
	la.removedMu.Lock()
	la.removedUserHandler = handler
	la.removedMu.Unlock()
}

// parseHtpasswd parses an htpasswd-formatted file (bcrypt only).
// Returns map of username → bcrypt hash, and set of admin usernames.
// Rejects non-bcrypt formats ($apr1$, {SHA}, $5$, $6$, plaintext, DES).
func parseHtpasswd(content []byte, adminUsers map[string]struct{}) (map[string][]byte, map[string]struct{}) {
	users := make(map[string][]byte)
	admins := make(map[string]struct{})

	for _, line := range strings.Split(string(content), "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}

		idx := strings.Index(line, ":")
		if idx < 0 {
			log.Printf("[local-auth] WARN: malformed line (no colon), skipping")
			continue
		}

		username := line[:idx]
		hash := line[idx+1:]

		// Validate bcrypt format: must start with $2 (covers $2a$, $2b$, $2y$)
		if !strings.HasPrefix(hash, "$2") {
			prefix := hash
			if len(prefix) > 6 {
				prefix = prefix[:6]
			}
			log.Printf("[local-auth] WARN: rejecting non-bcrypt hash for user %q (format: %s)", username, prefix)
			continue
		}

		users[username] = []byte(hash)
		if _, isAdmin := adminUsers[username]; isAdmin {
			admins[username] = struct{}{}
		}
	}

	return users, admins
}

// Auth implements Authenticator. It reads the session cookie and returns
// an Identity if the cookie is valid.
func (la *LocalAuthenticator) Auth(r *http.Request) (Identity, error) {
	cookie, err := r.Cookie("agenthive-session")
	if err != nil {
		return Identity{}, ErrNotApplicable
	}
	if sessionType(cookie.Value, la.sessionKey) == "oidc" {
		return Identity{}, errors.New("session belongs to another sign-in method")
	}

	id, err := la.verifySession(cookie.Value)
	if err != nil {
		return Identity{}, err
	}

	return id, nil
}

// sessionType identifies a signed cookie before it is handed to an
// authenticator. Legacy local cookies have username/hash fields and remain
// classified as local; malformed or invalid cookies are left to fail closed.
func sessionType(value string, key []byte) string {
	payload, err := verifySignedSession(value, key)
	if err != nil {
		return ""
	}
	var fields map[string]json.RawMessage
	if json.Unmarshal(payload, &fields) != nil {
		return ""
	}
	var via string
	_ = json.Unmarshal(fields["v"], &via)
	if via == "oidc" {
		return "oidc"
	}
	var username string
	if json.Unmarshal(fields["u"], &username) == nil && username != "" {
		return "local"
	}
	return ""
}

// HandleLogin handles POST /api/auth/login.
func (la *LocalAuthenticator) HandleLogin(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Username string `json:"username"`
		Password string `json:"password"`
	}
	if err := decodeJSON(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}

	if req.Username == "" || req.Password == "" {
		writeError(w, http.StatusBadRequest, errors.New("username and password are required"))
		return
	}

	// Get client IP for rate limiting (strip port so same IP shares window).
	clientIP, _, _ := net.SplitHostPort(r.RemoteAddr)
	if clientIP == "" {
		clientIP = r.RemoteAddr
	}

	// Check rate limit (failed attempts only).
	store := la.store.Load().(*userStore)
	hash, userExists := store.users[req.Username]

	if !userExists {
		// Rate limit check for non-existent users too.
		if !la.rateLimiter.Try(req.Username, clientIP) {
			retryAfter := la.rateLimiter.RetryAfter(req.Username, clientIP)
			w.Header().Set("Retry-After", fmt.Sprintf("%d", retryAfter))
			la.emitAudit(r, req.Username, "", http.StatusTooManyRequests)
			writeError(w, http.StatusTooManyRequests, fmt.Errorf("too many login attempts, try again in %ds", retryAfter))
			return
		}
		// Record the failure.
		la.rateLimiter.RecordFail(req.Username, clientIP)
		// Compare against dummy hash for constant time.
		la.dummyMu.RLock()
		dummy := la.dummyHash
		la.dummyMu.RUnlock()
		_ = bcrypt.CompareHashAndPassword(dummy, []byte(req.Password))
		la.emitAudit(r, req.Username, "", http.StatusUnauthorized)
		writeError(w, http.StatusUnauthorized, errors.New("invalid username or password"))
		return
	}

	// Rate limit check before bcrypt comparison.
	if !la.rateLimiter.Try(req.Username, clientIP) {
		retryAfter := la.rateLimiter.RetryAfter(req.Username, clientIP)
		w.Header().Set("Retry-After", fmt.Sprintf("%d", retryAfter))
		la.emitAudit(r, req.Username, "", http.StatusTooManyRequests)
		writeError(w, http.StatusTooManyRequests, fmt.Errorf("too many login attempts, try again in %ds", retryAfter))
		return
	}

	// Compare password.
	if err := bcrypt.CompareHashAndPassword(hash, []byte(req.Password)); err != nil {
		// Record the failure.
		la.rateLimiter.RecordFail(req.Username, clientIP)
		la.emitAudit(r, req.Username, "", http.StatusUnauthorized)
		writeError(w, http.StatusUnauthorized, errors.New("invalid username or password"))
		return
	}

	// Success — mint session cookie.
	hashFingerprint := fmt.Sprintf("%x", sha256.Sum256(hash))
	cookieValue := mintSession(req.Username, hashFingerprint, la.sessionKey)

	http.SetCookie(w, &http.Cookie{
		Name:     "agenthive-session",
		Value:    cookieValue,
		Path:     "/",
		MaxAge:   43200, // 12 hours
		HttpOnly: true,
		Secure:   true,
		SameSite: http.SameSiteLaxMode,
	})

	role := la.roleForUser(req.Username)
	la.emitAudit(r, req.Username, "local:"+req.Username, http.StatusOK)
	writeJSON(w, http.StatusOK, map[string]string{
		"subject": "local:" + req.Username,
		"role":    role,
	})
}

// HandleLogout handles POST /api/auth/logout.
func (la *LocalAuthenticator) HandleLogout(w http.ResponseWriter, r *http.Request) {
	id := identityFromContext(r.Context())
	username := ""
	if id.Name != "" {
		username = id.Name
	}
	http.SetCookie(w, &http.Cookie{
		Name:     "agenthive-session",
		Value:    "",
		Path:     "/",
		Expires:  time.Date(2001, time.January, 1, 0, 0, 0, 0, time.UTC),
		MaxAge:   -1,
		HttpOnly: true,
		Secure:   true,
		SameSite: http.SameSiteLaxMode,
	})
	la.emitAudit(r, username, id.Subject, http.StatusNoContent)
	w.WriteHeader(http.StatusNoContent)
}

// emitAudit writes a login/logout audit line. The password never appears
// in the record; only the username is logged as the target.
func (la *LocalAuthenticator) emitAudit(r *http.Request, username, actorSubject string, status int) {
	if la.audit == nil {
		return
	}
	rec := AuditRecord{
		RequestID: requestIDFromContext(r.Context()),
		Client:    r.RemoteAddr,
		Action:    r.Method + " /api/auth/" + r.URL.Path[len("/api/auth/"):],
		Status:    status,
	}
	rec.Actor.Subject = actorSubject
	if actorSubject != "" {
		rec.Actor.Role = la.roleForUser(strings.TrimPrefix(actorSubject, "local:"))
		rec.Actor.Via = "local"
	}
	if username != "" {
		rec.Target.Kind = "user"
		rec.Target.Name = username
	}
	la.audit.Log(rec)
}

// RoleForSubject implements subjectRoleResolver for the terminal/browser
// path tokens: "local:<user>" -> the user's current role; known is false
// if the user is no longer in the users Secret (or the subject isn't local).
func (la *LocalAuthenticator) RoleForSubject(subject string) (string, bool) {
	username, ok := strings.CutPrefix(subject, "local:")
	if !ok {
		return "", false
	}
	store := la.store.Load().(*userStore)
	if _, exists := store.users[username]; !exists {
		return "", false
	}
	return la.roleForUser(username), true
}

// roleForUser returns the role for a given username.
func (la *LocalAuthenticator) roleForUser(username string) string {
	store := la.store.Load().(*userStore)
	if _, isAdmin := store.adminUsers[username]; isAdmin {
		return "admin"
	}
	return "user"
}

func (la *LocalAuthenticator) verifySession(cookieValue string) (Identity, error) {
	// Split on "." — format is base64url(payload).base64url(mac)
	dotIdx := strings.Index(cookieValue, ".")
	if dotIdx < 0 {
		return Identity{}, errors.New("invalid session cookie format")
	}

	payloadB64 := cookieValue[:dotIdx]

	// Decode payload.
	payload, err := base64.RawURLEncoding.DecodeString(payloadB64)
	if err != nil {
		return Identity{}, errors.New("invalid session cookie payload")
	}

	if _, err := verifySignedSession(cookieValue, la.sessionKey); err != nil {
		return Identity{}, err
	}

	// Parse payload JSON.
	var p struct {
		Username string `json:"u"`
		Expiry   int64  `json:"e"`
		Hash     string `json:"h"`
	}
	if err := json.Unmarshal(payload, &p); err != nil {
		return Identity{}, errors.New("invalid session cookie payload")
	}

	// Check expiry.
	if time.Now().Unix() > p.Expiry {
		return Identity{}, errors.New("session expired")
	}

	// Verify hash fingerprint.
	store := la.store.Load().(*userStore)
	currentHash, userExists := store.users[p.Username]
	if !userExists {
		return Identity{}, errors.New("user not found")
	}

	currentFingerprint := fmt.Sprintf("%x", sha256.Sum256(currentHash))
	if currentFingerprint != p.Hash {
		return Identity{}, errors.New("session invalidated: credentials changed")
	}

	return Identity{
		Subject: "local:" + p.Username,
		Name:    p.Username,
		Via:     "local",
		Role:    la.roleForUser(p.Username),
	}, nil
}

// mintSession creates a session cookie value.
func mintSession(username, hashFingerprint string, signingKey []byte) string {
	expiry := time.Now().Add(12 * time.Hour).Unix()
	payload := struct {
		U string `json:"u"`
		E int64  `json:"e"`
		H string `json:"h"`
	}{
		U: username,
		E: expiry,
		H: hashFingerprint,
	}

	payloadBytes, _ := json.Marshal(payload)
	return signSessionPayload(payloadBytes, signingKey)
}

// Rate limiter methods.

// Try checks if a login attempt is allowed. Returns false if rate limited.
// Checks both per-(username,ip) and per-username limits.
func (rl *LoginRateLimiter) Try(username, clientIP string) bool {
	rl.mu.Lock()
	defer rl.mu.Unlock()

	now := time.Now()
	windowStart := now.Add(-1 * time.Minute)

	userIPKey := username + "|" + clientIP

	// Check per-user+IP limit (10/min).
	sw := rl.perUserIP[userIPKey]
	sw.timestamps = filterTimestamps(sw.timestamps, windowStart)
	if len(sw.timestamps) == 0 {
		delete(rl.perUserIP, userIPKey)
	} else {
		rl.perUserIP[userIPKey] = sw
	}
	if len(sw.timestamps) >= 10 {
		return false
	}

	// Check per-user limit (30/min).
	sw2 := rl.perUser[username]
	sw2.timestamps = filterTimestamps(sw2.timestamps, windowStart)
	if len(sw2.timestamps) == 0 {
		delete(rl.perUser, username)
	} else {
		rl.perUser[username] = sw2
	}
	if len(sw2.timestamps) >= 30 {
		return false
	}

	return true
}

// RecordFail records a failed login attempt.
func (rl *LoginRateLimiter) RecordFail(username, clientIP string) {
	rl.mu.Lock()
	defer rl.mu.Unlock()

	now := time.Now()
	windowStart := now.Add(-1 * time.Minute)

	userIPKey := username + "|" + clientIP

	sw := rl.perUserIP[userIPKey]
	sw.timestamps = append(filterTimestamps(sw.timestamps, windowStart), now)
	if len(sw.timestamps) == 0 {
		delete(rl.perUserIP, userIPKey)
	} else {
		rl.perUserIP[userIPKey] = sw
	}

	sw2 := rl.perUser[username]
	sw2.timestamps = append(filterTimestamps(sw2.timestamps, windowStart), now)
	if len(sw2.timestamps) == 0 {
		delete(rl.perUser, username)
	} else {
		rl.perUser[username] = sw2
	}

	// Cap total keys to prevent unbounded memory growth from random usernames.
	rl.sweepIfOverLimit()
}

func (rl *LoginRateLimiter) sweepIfOverLimit() {
	if len(rl.perUser) > maxRateLimiterKeys {
		cutoff := time.Now().Add(-1 * time.Minute)
		for k, sw := range rl.perUser {
			sw.timestamps = filterTimestamps(sw.timestamps, cutoff)
			if len(sw.timestamps) == 0 {
				delete(rl.perUser, k)
			}
		}
	}
	if len(rl.perUserIP) > maxRateLimiterKeys {
		cutoff := time.Now().Add(-1 * time.Minute)
		for k, sw := range rl.perUserIP {
			sw.timestamps = filterTimestamps(sw.timestamps, cutoff)
			if len(sw.timestamps) == 0 {
				delete(rl.perUserIP, k)
			}
		}
	}
}

// RetryAfter returns the number of seconds until the rate limit resets.
func (rl *LoginRateLimiter) RetryAfter(username, clientIP string) int {
	rl.mu.Lock()
	defer rl.mu.Unlock()

	userIPKey := username + "|" + clientIP
	minRetry := 60

	// Check per-user+IP.
	sw := rl.perUserIP[userIPKey]
	if len(sw.timestamps) > 0 {
		oldest := sw.timestamps[0]
		secs := int(60 - time.Since(oldest).Seconds())
		if secs > 0 && secs < minRetry {
			minRetry = secs
		}
	}

	// Check per-user.
	sw2 := rl.perUser[username]
	if len(sw2.timestamps) > 0 {
		oldest := sw2.timestamps[0]
		secs := int(60 - time.Since(oldest).Seconds())
		if secs > 0 && secs < minRetry {
			minRetry = secs
		}
	}

	return minRetry
}

func filterTimestamps(timestamps []time.Time, after time.Time) []time.Time {
	result := make([]time.Time, 0, len(timestamps))
	for _, t := range timestamps {
		if t.After(after) {
			result = append(result, t)
		}
	}
	return result
}
