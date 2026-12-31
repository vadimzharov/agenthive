package apiserver

import (
	"context"
	"encoding/json"
	"errors"
	"testing"

	v1alpha1 "github.com/vadimzharov/agenthive/api/v1alpha1"
	"github.com/vadimzharov/agenthive/internal/chatapi"
	"github.com/vadimzharov/agenthive/internal/instances"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
)

type testTeamLookup struct {
	team *v1alpha1.Team
	err  error
}

func (f testTeamLookup) ForAgent(context.Context, string) (*v1alpha1.Team, error) {
	return f.team, f.err
}

func TestChatRunTeamContextRechecksBothMembersAndAddsDescriptions(t *testing.T) {
	k8s, dyn, _ := newAPIKeyE2EClients(t)
	store := instances.NewStore(k8s, dyn, apiKeyE2ENamespace)
	p := instances.NewProvisioner(k8s, dyn, nil, nil, store, nil, nil, nil, instances.ProvisionerConfig{}, nil)
	for _, spec := range []instances.StoredSpec{
		{Name: "developer", ID: "bcdfghjklmnp", Namespace: "hive-bcdfghjklmnp", Owner: "local:alice", AgentType: instances.AgentType("codex"), Capabilities: map[string]json.RawMessage{"chat": json.RawMessage(`{}`)}},
		{Name: "architect", ID: "bcdfghjklmnq", Namespace: "hive-bcdfghjklmnq", Owner: "local:alice", AgentType: instances.AgentType("claude"), Capabilities: map[string]json.RawMessage{"chat": json.RawMessage(`{}`)}},
	} {
		if err := store.Reserve(context.Background(), spec, "test"); err != nil {
			t.Fatal(err)
		}
	}
	team := &v1alpha1.Team{ObjectMeta: metav1.ObjectMeta{Name: "team-team-id", UID: "changing-uid"}, Spec: v1alpha1.TeamSpec{Name: "platform", Owner: "local:alice", Agents: []v1alpha1.TeamAgent{{AgentID: "bcdfghjklmnp", Role: "developer", Description: "writes code"}, {AgentID: "bcdfghjklmnq", Role: "architect", Description: "reviews design"}}}}
	conversation := chatapi.Run{AgentID: "bcdfghjklmnq", Owner: "local:alice", Between: &chatapi.Between{TeamID: "team-id", TeamName: "platform", From: chatapi.Peer{AgentID: "bcdfghjklmnp"}, To: chatapi.Peer{AgentID: "bcdfghjklmnq"}}}
	c := &chatRuns{provisioner: p, teamLookup: testTeamLookup{team: team}}
	ctx, decision := c.teamContext(context.Background(), conversation)
	if decision != nil || ctx == nil || ctx.OwnRole != "architect" || len(ctx.Peers) != 1 || ctx.Peers[0].Description != "writes code" {
		t.Fatalf("context=%+v decision=%+v", ctx, decision)
	}
	team.Spec.Agents = team.Spec.Agents[1:]
	_, decision = c.teamContext(context.Background(), conversation)
	if decision == nil || decision.State != chatapi.RunRejected || decision.Detail != "The agents aren't in the same team anymore." {
		t.Fatalf("membership race decision = %+v", decision)
	}
	c.teamLookup = testTeamLookup{err: errors.New("temporary read error")}
	_, decision = c.teamContext(context.Background(), conversation)
	if decision == nil || decision.State != chatapi.RunRetry {
		t.Fatalf("lookup error decision = %+v", decision)
	}
	ownerConversation := chatapi.Run{AgentID: "bcdfghjklmnq", Owner: "local:alice"}
	context, decision := c.teamContext(context.Background(), ownerConversation)
	if context != nil || decision != nil {
		t.Fatalf("owner conversation was held for team lookup: context=%+v decision=%+v", context, decision)
	}
}
