package apiserver

import (
	"context"
	"crypto"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"sync"
	"time"

	"github.com/coreos/go-oidc/v3/oidc"
	jose "github.com/go-jose/go-jose/v4"
)

// jwksMinRefetchInterval bounds how often the JWKS URL is fetched.
const jwksMinRefetchInterval = 10 * time.Second

// refreshingKeySet is an oidc.KeySet that verifies against the last fetched
// JWKS (via go-oidc's StaticKeySet) and refetches the JWKS at most once per
// jwksMinRefetchInterval.
//
// Why not oidc.RemoteKeySet: it refetches on every cache miss -- an unknown
// kid, but also a bad signature under a known kid (go-oidc v3.21
// jwks.go:163-176) -- and only collapses parallel fetches (inflight), so a
// stream of forged tokens becomes a stream of requests to the IdP. A wrapper
// can't tell beforehand whether a call will hit the network, so the cache is
// held here instead. Algorithm, iss, aud, exp and nbf checks stay in go-oidc's
// IDTokenVerifier.
type refreshingKeySet struct {
	url         string
	client      *http.Client
	minInterval time.Duration

	mu        sync.RWMutex
	keys      *oidc.StaticKeySet
	lastFetch time.Time
	fetchMu   sync.Mutex // serializes fetches
	fetches   int        // for tests
}

func newRefreshingKeySet(url string, client *http.Client) *refreshingKeySet {
	if client == nil {
		client = &http.Client{Timeout: 10 * time.Second}
	}
	return &refreshingKeySet{url: url, client: client, minInterval: jwksMinRefetchInterval}
}

func (k *refreshingKeySet) current() *oidc.StaticKeySet {
	k.mu.RLock()
	defer k.mu.RUnlock()
	return k.keys
}

// VerifySignature implements oidc.KeySet.
func (k *refreshingKeySet) VerifySignature(ctx context.Context, jwt string) ([]byte, error) {
	if ks := k.current(); ks != nil {
		if payload, err := ks.VerifySignature(ctx, jwt); err == nil {
			return payload, nil
		}
	}
	if err := k.refresh(ctx); err != nil {
		return nil, err
	}
	if ks := k.current(); ks != nil {
		return ks.VerifySignature(ctx, jwt)
	}
	return nil, errors.New("no JWKS keys available")
}

// refresh fetches the JWKS unless it was fetched less than minInterval ago.
// A caller that waited on a concurrent fetch reuses its result.
func (k *refreshingKeySet) refresh(ctx context.Context) error {
	k.mu.RLock()
	before := k.lastFetch
	k.mu.RUnlock()

	k.fetchMu.Lock()
	defer k.fetchMu.Unlock()

	k.mu.RLock()
	last := k.lastFetch
	k.mu.RUnlock()
	if last != before {
		return nil // another caller fetched while we waited
	}
	if !last.IsZero() && time.Since(last) < k.minInterval {
		log.Printf("JWT auth failed: reason=jwks_refetch_rate_limited")
		return errors.New("signature not verified by cached keys; JWKS refetch rate-limited")
	}

	keys, err := k.fetch(ctx)
	k.mu.Lock()
	k.lastFetch = time.Now()
	k.fetches++
	if err == nil {
		k.keys = &oidc.StaticKeySet{PublicKeys: keys}
	}
	k.mu.Unlock()
	if err != nil {
		log.Printf("JWT auth: fetching JWKS from %s failed: %v", k.url, err)
		return fmt.Errorf("fetching JWKS: %w", err)
	}
	return nil
}

func (k *refreshingKeySet) fetch(ctx context.Context) ([]crypto.PublicKey, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, k.url, nil)
	if err != nil {
		return nil, err
	}
	resp, err := k.client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("status %d", resp.StatusCode)
	}
	var set jose.JSONWebKeySet
	if err := json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&set); err != nil {
		return nil, fmt.Errorf("decoding JWKS: %w", err)
	}
	var keys []crypto.PublicKey
	for _, key := range set.Keys {
		if key.Use != "" && key.Use != "sig" {
			continue
		}
		if !key.IsPublic() {
			continue
		}
		keys = append(keys, key.Key)
	}
	if len(keys) == 0 {
		return nil, errors.New("JWKS has no public signing keys")
	}
	return keys, nil
}

func (k *refreshingKeySet) fetchCount() int {
	k.mu.RLock()
	defer k.mu.RUnlock()
	return k.fetches
}
