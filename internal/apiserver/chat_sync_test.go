package apiserver

import (
	"context"
	"errors"
	"testing"

	"github.com/vadimzharov/agenthive/internal/chatapi"
	"github.com/vadimzharov/agenthive/internal/instances"
)

type chatSyncStub struct {
	chatapi.Service
	known   []chatapi.Agent
	updates []chatapi.Agent
	deleted []string
	listErr error
}

func (s *chatSyncStub) Agents(context.Context) ([]chatapi.Agent, error) { return s.known, s.listErr }
func (s *chatSyncStub) UpdateAgent(_ context.Context, id, name, owner string) error {
	s.updates = append(s.updates, chatapi.Agent{ID: id, Name: name, Owner: owner})
	return nil
}
func (s *chatSyncStub) DeleteAgent(_ context.Context, id string) error {
	s.deleted = append(s.deleted, id)
	return nil
}
func TestReconcileChatAgentsUpdatesOnlyChangedAndDeletesDirectNotFound(t *testing.T) {
	ctx := context.Background()
	svc := &chatSyncStub{known: []chatapi.Agent{{ID: "same", Name: "Same", Owner: "alice"}, {ID: "rename", Name: "Old", Owner: "alice"}, {ID: "transfer", Name: "Moved", Owner: "alice"}, {ID: "gone", Name: "Gone", Owner: "alice"}, {ID: "uncertain", Name: "Unknown", Owner: "alice"}}}
	current := []chatapi.Agent{{ID: "same", Name: "Same", Owner: "alice"}, {ID: "rename", Name: "New", Owner: "alice"}, {ID: "transfer", Name: "Moved", Owner: "bob"}, {ID: "never-asked", Name: "New", Owner: "alice"}}
	reconcileChatAgents(ctx, svc, svc.known, current, nil, func(id string) error {
		if id == "gone" {
			return instances.ErrNotFound
		}
		return errors.New("read failed")
	})
	if len(svc.updates) != 2 || svc.updates[0].ID != "rename" || svc.updates[1].ID != "transfer" {
		t.Fatalf("updates=%+v", svc.updates)
	}
	if len(svc.deleted) != 1 || svc.deleted[0] != "gone" {
		t.Fatalf("deleted=%v", svc.deleted)
	}
}
func TestReconcileChatAgentsDoesNothingWhenListingFails(t *testing.T) {
	svc := &chatSyncStub{known: []chatapi.Agent{{ID: "gone", Name: "Gone", Owner: "alice"}}}
	reconcileChatAgents(context.Background(), svc, svc.known, nil, errors.New("list failed"), func(string) error { return instances.ErrNotFound })
	if len(svc.updates) != 0 || len(svc.deleted) != 0 {
		t.Fatalf("updates=%v deleted=%v", svc.updates, svc.deleted)
	}
}

func TestChatSyncPausesDuringRestore(t *testing.T) {
	for _, tc := range []struct {
		name                      string
		uploading, applying, want bool
	}{{"idle", false, false, false}, {"upload", true, false, true}, {"apply", false, true, true}} {
		t.Run(tc.name, func(t *testing.T) {
			state := &restoreAPIState{uploading: tc.uploading, applying: tc.applying}
			if got := chatSyncPaused(state); got != tc.want {
				t.Fatalf("paused=%v want %v", got, tc.want)
			}
		})
	}
}
