package apiserver

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"log"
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
	clientset   kubernetes.Interface
	namespace   string
	secretName  string
	adminUsers  map[string]struct{}
	sessionKey  []byte
	store       atomic.Value // *userStore
	dummyHash   []byte       // bcrypt hash of "dummy" for constant-time comparison
	rateLimiter *LoginRateLimiter
	stopCh      chan struct{}
}

// userStore holds the parsed user data, swapped atomically on Secret updates.
type userStore struct {
	users      map[string][]byte // username → bcrypt hash
	adminUsers map[string]struct{}
}

// LoginRateLimiter tracks failed login attempts per (username, clientIP)
// and per username (cross-client), using sliding window counters.
type LoginRateLimiter struct {
	mu        sync.Mutex
	perUserIP map[string]slidingWindow // "username|ip" → window
	perUser   map[string]slidingWindow // "username" → window
}

type slidingWindow struct {
	timestamps []time.Time
}

// NewLocalAuthenticator creates a new LocalAuthenticator.
func NewLocalAuthenticator(
	clientset kubernetes.Interface,
	namespace, secretName string,
	adminUsers []string,
	sessionKey []byte,
) *LocalAuthenticator {
	adminMap := make(map[string]struct{}, len(adminUsers))
	for _, u := range adminUsers {
		adminMap[u] = struct{}{}
	}

	// Generate a dummy bcrypt hash for constant-time comparison of unknown users.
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
		log.Printf("[local-auth] users Secret %q: no valid users found", sec.Name)
		return
	}

	la.store.Store(&userStore{
		users:      users,
		adminUsers: adminUsers,
	})
	log.Printf("[local-auth] loaded %d user(s) from Secret %q", len(users), sec.Name)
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
		return Identity{}, errors.New("no session cookie")
	}

	id, err := la.verifySession(cookie.Value)
	if err != nil {
		return Identity{}, err
	}

	return id, nil
}

// HandleLogin handles POST /api/auth/login.
func (la *LocalAuthenticator) HandleLogin(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Username string `json:"username"`
		Password string `json:"password"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, errors.New("invalid request body"))
		return
	}

	if req.Username == "" || req.Password == "" {
		writeError(w, http.StatusBadRequest, errors.New("username and password are required"))
		return
	}

	// Get client IP for rate limiting.
	clientIP := r.RemoteAddr

	// Check rate limit (failed attempts only).
	store := la.store.Load().(*userStore)
	hash, userExists := store.users[req.Username]

	if !userExists {
		// Rate limit check for non-existent users too.
		if !la.rateLimiter.Try(req.Username, clientIP) {
			retryAfter := la.rateLimiter.RetryAfter(req.Username, clientIP)
			w.Header().Set("Retry-After", fmt.Sprintf("%d", retryAfter))
			writeError(w, http.StatusTooManyRequests, fmt.Errorf("too many login attempts, try again in %ds", retryAfter))
			return
		}
		// Record the failure.
		la.rateLimiter.RecordFail(req.Username, clientIP)
		// Compare against dummy hash for constant time.
		_ = bcrypt.CompareHashAndPassword(la.dummyHash, []byte(req.Password))
		writeError(w, http.StatusUnauthorized, errors.New("invalid username or password"))
		return
	}

	// Rate limit check before bcrypt comparison.
	if !la.rateLimiter.Try(req.Username, clientIP) {
		retryAfter := la.rateLimiter.RetryAfter(req.Username, clientIP)
		w.Header().Set("Retry-After", fmt.Sprintf("%d", retryAfter))
		writeError(w, http.StatusTooManyRequests, fmt.Errorf("too many login attempts, try again in %ds", retryAfter))
		return
	}

	// Compare password.
	if err := bcrypt.CompareHashAndPassword(hash, []byte(req.Password)); err != nil {
		// Record the failure.
		la.rateLimiter.RecordFail(req.Username, clientIP)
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

	writeJSON(w, http.StatusOK, map[string]string{
		"subject": "local:" + req.Username,
		"role":    la.roleForUser(req.Username),
	})
}

// HandleLogout handles POST /api/auth/logout.
func (la *LocalAuthenticator) HandleLogout(w http.ResponseWriter, r *http.Request) {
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
	w.WriteHeader(http.StatusNoContent)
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
	macB64 := cookieValue[dotIdx+1:]

	// Decode payload.
	payload, err := base64.RawURLEncoding.DecodeString(payloadB64)
	if err != nil {
		return Identity{}, errors.New("invalid session cookie payload")
	}

	// Decode MAC.
	expectedMAC, err := base64.RawURLEncoding.DecodeString(macB64)
	if err != nil {
		return Identity{}, errors.New("invalid session cookie MAC")
	}

	// Verify MAC.
	mac := hmacSHA256(la.sessionKey, []byte(payloadB64))
	if !hmac.Equal(mac, expectedMAC) {
		return Identity{}, errors.New("invalid session cookie MAC")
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
	payloadB64 := base64.RawURLEncoding.EncodeToString(payloadBytes)

	mac := hmacSHA256(signingKey, []byte(payloadB64))
	macB64 := base64.RawURLEncoding.EncodeToString(mac)

	return payloadB64 + "." + macB64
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
	if len(sw.timestamps) >= 10 {
		return false
	}

	// Check per-user limit (30/min).
	sw2 := rl.perUser[username]
	sw2.timestamps = filterTimestamps(sw2.timestamps, windowStart)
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
	rl.perUserIP[userIPKey] = sw

	sw2 := rl.perUser[username]
	sw2.timestamps = append(filterTimestamps(sw2.timestamps, windowStart), now)
	rl.perUser[username] = sw2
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
