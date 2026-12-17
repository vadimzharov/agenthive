// Package apikeys provides the API-key store: generation, hashing,
// per-key Secret CRUD, quota enforcement, and expiry settings.
package apikeys

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"strings"
	"time"
	"unicode"

	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/kubernetes"
)

const (
	// KeyPrefix is the bearer prefix for API keys.
	KeyPrefix = "ahk_"

	// IDLen is the number of random bytes for the key ID (96 bits).
	IDLen = 12

	// SecretLen is the number of random bytes for the key secret (256 bits).
	SecretLen = 32

	// DefaultExpiryDays is the default key lifetime in days.
	DefaultExpiryDays = 30

	// MaxExpiryDays is the maximum allowed key lifetime in days.
	MaxExpiryDays = 90

	// MaxKeysPerUser is the maximum number of active keys per user.
	MaxKeysPerUser = 10

	// CleanupThreshold is how long after expiry a key Secret is deleted.
	CleanupThreshold = 7 * 24 * time.Hour

	// LabelManagedBy is the managed-by label value.
	LabelManagedBy = "agenthive"

	// LabelKeyOwner is the label for the owner-key hash (selector use).
	LabelKeyOwner    = "agenthive.io/owner-key"
	LabelKeyInstance = "agenthive.io/instance"

	LabelKeyKind      = "agenthive.io/kind"
	LabelKeyKindValue = "api-key"

	// AnnotationOwnerSubject is the owner subject annotation.
	AnnotationOwnerSubject = "agenthive.io/owner-subject"

	// AnnotationOwnerEmail is the owner email annotation.
	AnnotationOwnerEmail         = "agenthive.io/owner-email"
	AnnotationOwnerEmailVerified = "agenthive.io/owner-email-verified"

	AnnotationProxySubject = "agenthive.io/proxy-subject"

	// AnnotationDisplayName is the display name annotation.
	AnnotationDisplayName = "agenthive.io/display-name"

	// AnnotationScope is the scope annotation.
	AnnotationScope = "agenthive.io/scope"

	// AnnotationCreatedAt is the creation time annotation.
	AnnotationCreatedAt = "agenthive.io/created-at"

	// AnnotationExpiresAt is the expiry time annotation.
	AnnotationExpiresAt = "agenthive.io/expires-at"

	// AnnotationLastUsedAt is the last-used time annotation.
	AnnotationLastUsedAt = "agenthive.io/last-used-at"

	// AnnotationKeyName is the key name annotation.
	AnnotationKeyName = "agenthive.io/key-name"

	// AnnotationKeyID is the key ID annotation (short prefix part).
	AnnotationKeyID = "agenthive.io/key-id"
)

// Scope is the API key access scope.
type Scope string

const (
	ScopeFull     Scope = "full"
	ScopeReadOnly Scope = "read-only"
	ScopeInstance Scope = "instance"
)

// Key is the metadata returned in list responses.
type Key struct {
	ID                 string `json:"id"`
	Name               string `json:"name"`
	Key                string `json:"key,omitempty"` // only in create response
	Owner              string `json:"owner"`
	OwnerEmail         string `json:"-"`
	OwnerEmailVerified bool   `json:"-"`
	ProxySubject       string `json:"-"`
	Scope              Scope  `json:"scope"`
	CreatedAt          string `json:"createdAt"`
	ExpiresAt          string `json:"expiresAt"`
	LastUsed           string `json:"lastUsed,omitempty"`
	Status             string `json:"status"`
	Instance           string `json:"instance,omitempty"`
}

// CreateRequest is the request body for creating a new API key.
type CreateRequest struct {
	Name      string `json:"name"`
	Scope     Scope  `json:"scope"`
	ExpiresAt string `json:"expiresAt,omitempty"`
}

// Store manages API key Secrets in a Kubernetes namespace.
type Store struct {
	client    kubernetes.Interface
	namespace string
}

// InstanceKeyResolver validates that an instance exists during startup cleanup.
type InstanceKeyResolver func(context.Context, string) (bool, error)

// IssueInstanceKey replaces any existing key for the instance and writes the
// generated value to the instance namespace. The value is never read back.
func (s *Store) IssueInstanceKey(ctx context.Context, instanceID, instanceNamespace, keyName string) (string, error) {
	if instanceID == "" || instanceNamespace == "" {
		return "", errors.New("instance ID and namespace are required")
	}
	if !ValidKeyName(keyName) {
		return "", errors.New("key name must be 1-64 printable characters")
	}
	if err := s.RevokeInstanceKey(ctx, instanceID, instanceNamespace); err != nil {
		return "", err
	}
	value, id := GenerateKey()
	sec := &corev1.Secret{ObjectMeta: metav1.ObjectMeta{Name: SecretName(id), Namespace: s.namespace,
		Labels:      map[string]string{"app.kubernetes.io/managed-by": LabelManagedBy, LabelKeyKind: LabelKeyKindValue, LabelKeyInstance: instanceID},
		Annotations: map[string]string{AnnotationScope: string(ScopeInstance), AnnotationKeyName: keyName, AnnotationKeyID: id, AnnotationCreatedAt: time.Now().UTC().Format(time.RFC3339)}},
		Data: map[string][]byte{"digest": HashSecret(value)}}
	if _, err := s.client.CoreV1().Secrets(s.namespace).Create(ctx, sec, metav1.CreateOptions{}); err != nil {
		return "", fmt.Errorf("creating instance API key Secret: %w", err)
	}
	podSecret := &corev1.Secret{ObjectMeta: metav1.ObjectMeta{Name: "agenthive-access", Namespace: instanceNamespace, Labels: map[string]string{"app.kubernetes.io/managed-by": LabelManagedBy}}, Data: map[string][]byte{"api-key": []byte(value)}}
	_ = s.client.CoreV1().Secrets(instanceNamespace).Delete(ctx, "agenthive-access", metav1.DeleteOptions{})
	if _, err := s.client.CoreV1().Secrets(instanceNamespace).Create(ctx, podSecret, metav1.CreateOptions{}); err != nil {
		_ = s.client.CoreV1().Secrets(s.namespace).Delete(ctx, sec.Name, metav1.DeleteOptions{})
		return "", fmt.Errorf("writing instance API key Secret: %w", err)
	}
	return id, nil
}

// ErrNoInstanceKey: the agent's namespace holds no key to register.
var ErrNoInstanceKey = errors.New("the agent's namespace has no AgentHive access key")

// RegisterInstanceKey registers the key an agent already has, after a
// restore from a backup (#994): it reads the value from the agent's own
// Secret, stores only its digest, and removes any other key of the agent.
// The agent keeps its key and its pod. The value is never logged or
// returned.
func (s *Store) RegisterInstanceKey(ctx context.Context, instanceID, instanceNamespace, keyName string) (string, error) {
	if instanceID == "" || instanceNamespace == "" {
		return "", errors.New("instance ID and namespace are required")
	}
	if !ValidKeyName(keyName) {
		return "", errors.New("key name must be 1-64 printable characters")
	}
	podSecret, err := s.client.CoreV1().Secrets(instanceNamespace).Get(ctx, "agenthive-access", metav1.GetOptions{})
	if apierrors.IsNotFound(err) {
		return "", ErrNoInstanceKey
	}
	if err != nil {
		return "", fmt.Errorf("reading the agent's key: %w", err)
	}
	id, _, ok := ParseKey(string(podSecret.Data["api-key"]))
	if !ok {
		return "", errors.New("the agent's AgentHive access key isn't valid")
	}
	digest := HashSecret(string(podSecret.Data["api-key"]))
	secs, err := s.client.CoreV1().Secrets(s.namespace).List(ctx, metav1.ListOptions{LabelSelector: LabelKeyKind + "=" + LabelKeyKindValue + "," + LabelKeyInstance + "=" + instanceID})
	if err != nil {
		return "", fmt.Errorf("listing instance API keys: %w", err)
	}
	registered := false
	for i := range secs.Items {
		sec := &secs.Items[i]
		if sec.Name == SecretName(id) && subtle.ConstantTimeCompare(sec.Data["digest"], digest) == 1 {
			registered = true
			continue
		}
		if err := s.client.CoreV1().Secrets(s.namespace).Delete(ctx, sec.Name, metav1.DeleteOptions{}); err != nil && !apierrors.IsNotFound(err) {
			return "", err
		}
	}
	if registered {
		return id, nil
	}
	sec := &corev1.Secret{ObjectMeta: metav1.ObjectMeta{Name: SecretName(id), Namespace: s.namespace,
		Labels:      map[string]string{"app.kubernetes.io/managed-by": LabelManagedBy, LabelKeyKind: LabelKeyKindValue, LabelKeyInstance: instanceID},
		Annotations: map[string]string{AnnotationScope: string(ScopeInstance), AnnotationKeyName: keyName, AnnotationKeyID: id, AnnotationCreatedAt: time.Now().UTC().Format(time.RFC3339)}},
		Data: map[string][]byte{"digest": digest}}
	if _, err := s.client.CoreV1().Secrets(s.namespace).Create(ctx, sec, metav1.CreateOptions{}); err != nil {
		if apierrors.IsAlreadyExists(err) {
			// The ID belongs to a key of something else: never take it over.
			return "", errors.New("the agent's key ID is already in use")
		}
		return "", fmt.Errorf("registering the agent's key: %w", err)
	}
	return id, nil
}

// RotateInstanceKey issues a replacement key, invalidating the previous value.
func (s *Store) RotateInstanceKey(ctx context.Context, instanceID, instanceNamespace, keyName string) (string, error) {
	return s.IssueInstanceKey(ctx, instanceID, instanceNamespace, keyName)
}

// RevokeInstanceKey removes the key for one instance and its pod Secret.
func (s *Store) RevokeInstanceKey(ctx context.Context, instanceID, instanceNamespace string) error {
	secs, err := s.client.CoreV1().Secrets(s.namespace).List(ctx, metav1.ListOptions{LabelSelector: LabelKeyKind + "=" + LabelKeyKindValue + "," + LabelKeyInstance + "=" + instanceID})
	if err != nil {
		return fmt.Errorf("listing instance API keys: %w", err)
	}
	for i := range secs.Items {
		if err := s.client.CoreV1().Secrets(s.namespace).Delete(ctx, secs.Items[i].Name, metav1.DeleteOptions{}); err != nil && !apierrors.IsNotFound(err) {
			return err
		}
	}
	if instanceID != "" && instanceNamespace != "" {
		if err := s.client.CoreV1().Secrets(instanceNamespace).Delete(ctx, "agenthive-access", metav1.DeleteOptions{}); err != nil && !apierrors.IsNotFound(err) {
			return fmt.Errorf("deleting instance API key Secret: %w", err)
		}
	}
	return nil
}

// InstanceKeyID returns only the metadata identifier for an instance key.
// It never reads the stored digest or the pod Secret value.
func (s *Store) InstanceKeyID(ctx context.Context, instanceID string) (string, error) {
	secs, err := s.client.CoreV1().Secrets(s.namespace).List(ctx, metav1.ListOptions{LabelSelector: LabelKeyKind + "=" + LabelKeyKindValue + "," + LabelKeyInstance + "=" + instanceID})
	if err != nil {
		return "", fmt.Errorf("listing instance API keys: %w", err)
	}
	for i := range secs.Items {
		if secs.Items[i].Annotations[AnnotationScope] == string(ScopeInstance) {
			return secs.Items[i].Annotations[AnnotationKeyID], nil
		}
	}
	return "", nil
}

// InstanceKeyMetadata returns only the public lifecycle metadata for an
// instance key. Secret data and digests are never read.
func (s *Store) InstanceKeyMetadata(ctx context.Context, instanceID string) (map[string]interface{}, bool, error) {
	secs, err := s.client.CoreV1().Secrets(s.namespace).List(ctx, metav1.ListOptions{LabelSelector: LabelKeyKind + "=" + LabelKeyKindValue + "," + LabelKeyInstance + "=" + instanceID})
	if err != nil {
		return nil, false, fmt.Errorf("listing instance API keys: %w", err)
	}
	for i := range secs.Items {
		sec := &secs.Items[i]
		if sec.Annotations[AnnotationScope] != string(ScopeInstance) {
			continue
		}
		meta := map[string]interface{}{"id": sec.Annotations[AnnotationKeyID], "createdAt": sec.Annotations[AnnotationCreatedAt], "lastUsed": nil}
		if used := sec.Annotations[AnnotationLastUsedAt]; used != "" {
			meta["lastUsed"] = used
		}
		return meta, true, nil
	}
	return nil, false, nil
}

// SweepInstanceKeys removes instance keys whose owning instance no longer exists.
func (s *Store) SweepInstanceKeys(ctx context.Context, exists InstanceKeyResolver) error {
	secs, err := s.client.CoreV1().Secrets(s.namespace).List(ctx, metav1.ListOptions{LabelSelector: LabelKeyKind + "=" + LabelKeyKindValue})
	if err != nil {
		return fmt.Errorf("listing instance API keys: %w", err)
	}
	for i := range secs.Items {
		if secs.Items[i].Annotations[AnnotationScope] != string(ScopeInstance) {
			continue
		}
		instance := secs.Items[i].Labels[LabelKeyInstance]
		ok, err := exists(ctx, instance)
		if err != nil {
			return err
		}
		if !ok {
			if err := s.client.CoreV1().Secrets(s.namespace).Delete(ctx, secs.Items[i].Name, metav1.DeleteOptions{}); err != nil && !apierrors.IsNotFound(err) {
				return err
			}
		}
	}
	return nil
}

// NewStore creates a new API key store.
func NewStore(client kubernetes.Interface, namespace string) *Store {
	return &Store{
		client:    client,
		namespace: namespace,
	}
}

// GenerateKey creates a new API key value: ahk_<id>_<secret>.
// The ID is lowercase hex (valid for K8s Secret names). The secret
// remains base64url (never used in a name).
func GenerateKey() (value, id string) {
	idBytes := make([]byte, IDLen)
	_, _ = rand.Read(idBytes)
	id = hex.EncodeToString(idBytes)

	secretBytes := make([]byte, SecretLen)
	_, _ = rand.Read(secretBytes)
	secret := base64.RawURLEncoding.EncodeToString(secretBytes)

	return KeyPrefix + id + "_" + secret, id
}

// HashSecret returns the SHA-256 digest of the secret portion of a key value.
func HashSecret(value string) []byte {
	secret := extractSecret(value)
	if secret == "" {
		return nil
	}
	h := sha256.Sum256([]byte(secret))
	return h[:]
}

// idEncodedLen is the length of the lowercase hex-encoded ID portion.
// IDLen (12 bytes) encodes to exactly 24 characters.
const idEncodedLen = IDLen * 2

// ParseKey validates the key format and extracts the ID and secret.
// Returns (id, secret, ok). ok is false if the format is invalid.
func ParseKey(value string) (id, secret string, ok bool) {
	if !strings.HasPrefix(value, KeyPrefix) {
		return "", "", false
	}
	rest := strings.TrimPrefix(value, KeyPrefix)
	// Format: <id>_<secret> where id is always idEncodedLen characters.
	if len(rest) < idEncodedLen+1 {
		return "", "", false
	}
	id = rest[:idEncodedLen]
	if rest[idEncodedLen] != '_' {
		return "", "", false
	}
	secret = rest[idEncodedLen+1:]

	// Validate lengths: ID must decode to IDLen bytes (hex), secret to SecretLen bytes (base64url).
	idDecoded, err := hex.DecodeString(id)
	if err != nil || len(idDecoded) != IDLen {
		return "", "", false
	}
	secretDecoded, err := base64.RawURLEncoding.DecodeString(secret)
	if err != nil || len(secretDecoded) != SecretLen {
		return "", "", false
	}
	return id, secret, true
}

func extractSecret(value string) string {
	_, secret, ok := ParseKey(value)
	if !ok {
		return ""
	}
	return secret
}

// OwnerKeyLabel returns a stable label value for the owner subject.
func OwnerKeyLabel(subject string) string {
	h := sha256.Sum256([]byte(subject))
	return "ok" + hex.EncodeToString(h[:8])
}

func proxySubject(subject string) string {
	if strings.HasPrefix(subject, "header:") {
		return strings.TrimPrefix(subject, "header:")
	}
	if strings.HasPrefix(subject, "jwt:") {
		if i := strings.LastIndex(subject, "#"); i >= 0 {
			return subject[i+1:]
		}
	}
	return ""
}

func ValidKeyName(name string) bool {
	if name == "" || len([]rune(name)) > 64 {
		return false
	}
	for _, r := range name {
		if !unicode.IsPrint(r) {
			return false
		}
	}
	return true
}

// SecretName returns the Kubernetes Secret name for a given key ID.
func SecretName(id string) string {
	return "agenthive-key-" + id
}

func isAPIKeySecret(sec *corev1.Secret) bool {
	return strings.HasPrefix(sec.Name, "agenthive-key-") && sec.Labels[LabelKeyKind] == LabelKeyKindValue
}

// Create creates a new API key Secret and returns the key metadata.
// The caller must pass the full key value (only used once, never stored).
func (s *Store) Create(ctx context.Context, ownerSubject, ownerEmail, displayName string, scope Scope, expiresAt time.Time, keyName string) (*Key, error) {
	return s.CreateWithEmailVerification(ctx, ownerSubject, ownerEmail, false, displayName, scope, expiresAt, keyName)
}

// CreateWithEmailVerification creates a key with whether its owner email was verified at sign-in.
func (s *Store) CreateWithEmailVerification(ctx context.Context, ownerSubject, ownerEmail string, ownerEmailVerified bool, displayName string, scope Scope, expiresAt time.Time, keyName string) (*Key, error) {
	if !ValidKeyName(keyName) {
		return nil, errors.New("key name must be 1-64 printable characters")
	}
	value, id := GenerateKey()
	secretName := SecretName(id)

	digest := HashSecret(value)

	ownerLabel := OwnerKeyLabel(ownerSubject)

	sec := &corev1.Secret{
		ObjectMeta: metav1.ObjectMeta{
			Name:      secretName,
			Namespace: s.namespace,
			Labels: map[string]string{
				"app.kubernetes.io/managed-by": LabelManagedBy,
				LabelKeyKind:                   LabelKeyKindValue,
				LabelKeyOwner:                  ownerLabel,
			},
			Annotations: map[string]string{
				AnnotationOwnerSubject:       ownerSubject,
				AnnotationOwnerEmail:         ownerEmail,
				AnnotationOwnerEmailVerified: fmt.Sprintf("%t", ownerEmailVerified),
				AnnotationProxySubject:       proxySubject(ownerSubject),
				AnnotationCreatedAt:          time.Now().UTC().Format(time.RFC3339),
				AnnotationExpiresAt:          expiresAt.UTC().Format(time.RFC3339),
				AnnotationScope:              string(scope),
				AnnotationKeyName:            keyName,
				AnnotationKeyID:              id,
			},
		},
		Data: map[string][]byte{
			"digest": digest,
		},
	}

	if ownerEmail != "" {
		sec.Annotations[AnnotationOwnerEmail] = ownerEmail
	}
	if displayName != "" {
		sec.Annotations[AnnotationDisplayName] = displayName
	}

	_, err := s.client.CoreV1().Secrets(s.namespace).Create(ctx, sec, metav1.CreateOptions{})
	if err != nil {
		return nil, fmt.Errorf("creating API key Secret: %w", err)
	}

	return &Key{
		ID:                 id,
		Name:               keyName,
		Key:                value,
		Owner:              ownerSubject,
		OwnerEmail:         ownerEmail,
		OwnerEmailVerified: ownerEmailVerified,
		ProxySubject:       proxySubject(ownerSubject),
		Scope:              scope,
		CreatedAt:          sec.Annotations[AnnotationCreatedAt],
		ExpiresAt:          sec.Annotations[AnnotationExpiresAt],
		Status:             "active",
	}, nil
}

// Get retrieves a key by ID and verifies the presented secret against the stored digest.
// Returns the key metadata if valid, or an error.
func (s *Store) Get(ctx context.Context, id, secret string) (*Key, error) {
	sec, err := s.client.CoreV1().Secrets(s.namespace).Get(ctx, SecretName(id), metav1.GetOptions{})
	if err != nil {
		if apierrors.IsNotFound(err) {
			return nil, ErrNotFound
		}
		return nil, fmt.Errorf("getting API key Secret: %w", err)
	}
	if !isAPIKeySecret(sec) {
		return nil, ErrNotFound
	}

	// Verify digest
	stored := sec.Data["digest"]
	presented := sha256.Sum256([]byte(secret))
	if subtle.ConstantTimeCompare(stored, presented[:]) != 1 {
		return nil, ErrInvalidKey
	}

	// Instance keys have no expiry. Personal keys retain their established expiry behavior.
	if sec.Annotations[AnnotationScope] != string(ScopeInstance) {
		expiresAt, err := time.Parse(time.RFC3339, sec.Annotations[AnnotationExpiresAt])
		if err != nil || time.Now().UTC().After(expiresAt) {
			return nil, ErrExpired
		}
	}

	// Update lastUsedAt (throttled to hourly)
	s.updateLastUsed(ctx, sec, id)

	return s.secretToKey(sec), nil
}

func (s *Store) updateLastUsed(_ context.Context, sec *corev1.Secret, id string) {
	lastUsed, _ := time.Parse(time.RFC3339, sec.Annotations[AnnotationLastUsedAt])
	if time.Since(lastUsed) < time.Hour {
		return
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = s.updateAnnotation(ctx, SecretName(id), AnnotationLastUsedAt, time.Now().UTC().Format(time.RFC3339))
	}()
}

func (s *Store) updateAnnotation(ctx context.Context, name, key, value string) error {
	patch := []byte(fmt.Sprintf(`[{"op":"add","path":"/metadata/annotations/%s","value":"%s"}]`,
		strings.ReplaceAll(key, "/", "~1"),
		strings.ReplaceAll(value, `"`, `\"`)))
	_, err := s.client.CoreV1().Secrets(s.namespace).Patch(ctx, name, "application/json-patch+json", patch, metav1.PatchOptions{})
	return err
}

func (s *Store) secretToKey(sec *corev1.Secret) *Key {
	now := time.Now().UTC()
	status := "active"
	if expires, err := time.Parse(time.RFC3339, sec.Annotations[AnnotationExpiresAt]); err == nil && now.After(expires) {
		status = "expired"
	}

	return &Key{
		ID:                 sec.Annotations[AnnotationKeyID],
		Name:               sec.Annotations[AnnotationKeyName],
		Owner:              sec.Annotations[AnnotationOwnerSubject],
		OwnerEmail:         sec.Annotations[AnnotationOwnerEmail],
		OwnerEmailVerified: sec.Annotations[AnnotationOwnerEmailVerified] == "true",
		ProxySubject:       sec.Annotations[AnnotationProxySubject],
		Scope:              Scope(sec.Annotations[AnnotationScope]),
		CreatedAt:          sec.Annotations[AnnotationCreatedAt],
		ExpiresAt:          sec.Annotations[AnnotationExpiresAt],
		Instance:           sec.Labels[LabelKeyInstance],
		LastUsed:           sec.Annotations[AnnotationLastUsedAt],
		Status:             status,
	}
}

// List returns all keys for a given owner. Admins can pass "" to list all.
func (s *Store) List(ctx context.Context, ownerSubject string) ([]*Key, error) {
	opts := metav1.ListOptions{LabelSelector: LabelKeyKind + "=" + LabelKeyKindValue}
	if ownerSubject != "" {
		opts.LabelSelector += "," + LabelKeyOwner + "=" + OwnerKeyLabel(ownerSubject)
	}
	secs, err := s.client.CoreV1().Secrets(s.namespace).List(ctx, opts)
	if err != nil {
		return nil, fmt.Errorf("listing API key Secrets: %w", err)
	}

	keys := make([]*Key, 0, len(secs.Items))
	for i := range secs.Items {
		if !isAPIKeySecret(&secs.Items[i]) {
			continue
		}
		if secs.Items[i].Annotations[AnnotationScope] == string(ScopeInstance) {
			continue
		}
		keys = append(keys, s.secretToKey(&secs.Items[i]))
	}

	// Cleanup expired keys
	s.cleanupExpired(ctx, secs.Items)

	return keys, nil
}

// CountActive returns the number of non-expired keys for a given owner.
func (s *Store) CountActive(ctx context.Context, ownerSubject string) (int, error) {
	keys, err := s.List(ctx, ownerSubject)
	if err != nil {
		return 0, err
	}
	count := 0
	for _, k := range keys {
		if k.Status == "active" {
			count++
		}
	}
	return count, nil
}

// Delete removes a key Secret by ID.
func (s *Store) Delete(ctx context.Context, id string) error {
	name := SecretName(id)
	sec, err := s.client.CoreV1().Secrets(s.namespace).Get(ctx, name, metav1.GetOptions{})
	if err != nil {
		if apierrors.IsNotFound(err) {
			return ErrNotFound
		}
		return fmt.Errorf("getting API key Secret: %w", err)
	}
	if !isAPIKeySecret(sec) {
		return ErrNotFound
	}
	if sec.Annotations[AnnotationScope] == string(ScopeInstance) {
		return ErrNotFound
	}
	if err := s.client.CoreV1().Secrets(s.namespace).Delete(ctx, name, metav1.DeleteOptions{}); err != nil {
		if apierrors.IsNotFound(err) {
			return ErrNotFound
		}
		return fmt.Errorf("deleting API key Secret: %w", err)
	}
	return nil
}

func (s *Store) cleanupExpired(ctx context.Context, secs []corev1.Secret) {
	now := time.Now().UTC()
	for i := range secs {
		if !isAPIKeySecret(&secs[i]) {
			continue
		}
		expiresAt, err := time.Parse(time.RFC3339, secs[i].Annotations[AnnotationExpiresAt])
		if err != nil {
			continue
		}
		if now.Sub(expiresAt) > CleanupThreshold {
			// Best-effort cleanup
			_ = s.client.CoreV1().Secrets(s.namespace).Delete(ctx, secs[i].Name, metav1.DeleteOptions{})
		}
	}
}

// ErrNotFound is returned when a key is not found.
var ErrNotFound = errors.New("API key not found")

// ErrInvalidKey is returned when the key secret doesn't match.
var ErrInvalidKey = errors.New("invalid API key")

// ErrExpired is returned when the key has expired.
var ErrExpired = errors.New("API key expired")

// ErrQuotaExceeded is returned when the user has too many active keys.
var ErrQuotaExceeded = fmt.Errorf("quota exceeded: %d active keys per user", MaxKeysPerUser)
