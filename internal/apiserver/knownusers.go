package apiserver

import (
	"context"
	"encoding/json"
	"log"
	"sort"
	"sync"
	"time"

	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/kubernetes"
	"k8s.io/client-go/util/retry"
)

const (
	knownUsersConfigMap = "agenthive-known-users"
	knownUsersKey       = "users.json"
	// knownUserRefresh is how stale a recorded lastSeen may get before a
	// request writes it again: one ConfigMap write per user per hour at
	// most, not one per request.
	knownUserRefresh = time.Hour
)

// KnownUser is a subject AgentHive has seen authenticate, with the display
// name and email it last came with (issue #275). Admins need it to find a
// user's current subject -- e.g. "jwt:<issuer>#<sub>" after a switch to
// auth.mode=proxy -- when moving ownership to it.
type KnownUser struct {
	Subject  string    `json:"subject"`
	Name     string    `json:"name,omitempty"`
	Email    string    `json:"email,omitempty"`
	LastSeen time.Time `json:"lastSeen"`
}

// KnownUsers records authenticated subjects in a ConfigMap in AgentHive's
// own namespace. Recording is best effort and asynchronous: it never
// delays or fails a request.
type KnownUsers struct {
	client    kubernetes.Interface
	namespace string

	mu      sync.Mutex
	written map[string]KnownUser // what this process last wrote (or is writing) per subject
}

func NewKnownUsers(client kubernetes.Interface, namespace string) *KnownUsers {
	return &KnownUsers{client: client, namespace: namespace, written: map[string]KnownUser{}}
}

// Seen records id unless it was recorded recently with the same name and
// email. Placeholder and token-only identities are skipped: "none:" isn't
// a person, and proxy-token requests carry only the subject.
func (k *KnownUsers) Seen(id Identity) {
	if k == nil || id.Subject == "" || id.Subject == "none:" || id.Via == "proxy-token" {
		return
	}
	now := time.Now().UTC()
	entry := KnownUser{Subject: id.Subject, Name: id.Name, Email: id.Email, LastSeen: now}
	k.mu.Lock()
	prev, ok := k.written[id.Subject]
	if ok && prev.Name == id.Name && prev.Email == id.Email && now.Sub(prev.LastSeen) < knownUserRefresh {
		k.mu.Unlock()
		return
	}
	k.written[id.Subject] = entry
	k.mu.Unlock()

	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		if err := k.write(ctx, entry); err != nil {
			log.Printf("known users: recording %s: %v", entry.Subject, err)
			k.mu.Lock()
			if k.written[entry.Subject] == entry {
				delete(k.written, entry.Subject) // retry on the next request
			}
			k.mu.Unlock()
		}
	}()
}

func (k *KnownUsers) write(ctx context.Context, entry KnownUser) error {
	return retry.RetryOnConflict(retry.DefaultBackoff, func() error {
		cms := k.client.CoreV1().ConfigMaps(k.namespace)
		cm, err := cms.Get(ctx, knownUsersConfigMap, metav1.GetOptions{})
		create := apierrors.IsNotFound(err)
		if err != nil && !create {
			return err
		}
		if create {
			cm = &corev1.ConfigMap{ObjectMeta: metav1.ObjectMeta{
				Name:      knownUsersConfigMap,
				Namespace: k.namespace,
				Labels:    map[string]string{"app.kubernetes.io/managed-by": "agenthive"},
			}}
		}
		users := decodeKnownUsers(cm.Data)
		users[entry.Subject] = entry
		raw, err := json.Marshal(users)
		if err != nil {
			return err
		}
		if cm.Data == nil {
			cm.Data = map[string]string{}
		}
		cm.Data[knownUsersKey] = string(raw)
		if create {
			_, err = cms.Create(ctx, cm, metav1.CreateOptions{})
			if apierrors.IsAlreadyExists(err) {
				// Raced with another writer: retry as an update.
				return apierrors.NewConflict(corev1.Resource("configmaps"), knownUsersConfigMap, err)
			}
			return err
		}
		_, err = cms.Update(ctx, cm, metav1.UpdateOptions{})
		return err
	})
}

// List returns the recorded users, most recently seen first.
func (k *KnownUsers) List(ctx context.Context) ([]KnownUser, error) {
	if k == nil {
		return nil, nil
	}
	cm, err := k.client.CoreV1().ConfigMaps(k.namespace).Get(ctx, knownUsersConfigMap, metav1.GetOptions{})
	if apierrors.IsNotFound(err) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	users := decodeKnownUsers(cm.Data)
	out := make([]KnownUser, 0, len(users))
	for _, u := range users {
		out = append(out, u)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].LastSeen.After(out[j].LastSeen) })
	return out, nil
}

func decodeKnownUsers(data map[string]string) map[string]KnownUser {
	users := map[string]KnownUser{}
	if raw := data[knownUsersKey]; raw != "" {
		if err := json.Unmarshal([]byte(raw), &users); err != nil {
			log.Printf("known users: ignoring unreadable %s: %v", knownUsersConfigMap, err)
			return map[string]KnownUser{}
		}
	}
	return users
}
