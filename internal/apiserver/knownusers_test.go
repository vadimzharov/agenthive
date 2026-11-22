package apiserver

import (
	"context"
	"testing"
	"time"

	"k8s.io/client-go/kubernetes/fake"
)

func TestKnownUsersRecordsSignedInSubjects(t *testing.T) {
	k := NewKnownUsers(fake.NewSimpleClientset(), "agenthive")
	k.Seen(Identity{Subject: "none:"})
	k.Seen(Identity{Subject: "local:alice", Via: "proxy-token"})
	k.Seen(Identity{Subject: "jwt:https://idp.example.com#a1", Name: "Alice", Email: "alice@example.com", Via: "proxy-jwt"})
	k.Seen(Identity{Subject: "local:bob", Via: "local"})

	var users []KnownUser
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		var err error
		if users, err = k.List(context.Background()); err != nil {
			t.Fatal(err)
		}
		if len(users) == 2 {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	got := map[string]KnownUser{}
	for _, u := range users {
		got[u.Subject] = u
	}
	if len(got) != 2 {
		t.Fatalf("recorded %v, want only the jwt and local:bob subjects", users)
	}
	if a := got["jwt:https://idp.example.com#a1"]; a.Email != "alice@example.com" || a.Name != "Alice" || a.LastSeen.IsZero() {
		t.Fatalf("jwt user = %+v", a)
	}

	// A nil store (tests, or recording disabled) is a no-op.
	var none *KnownUsers
	none.Seen(Identity{Subject: "local:x"})
	if l, err := none.List(context.Background()); err != nil || l != nil {
		t.Fatalf("nil List = %v %v", l, err)
	}
}
