package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"strings"

	"github.com/vadimzharov/agenthive/internal/chatapi"
)

type cliPeer struct {
	Role        string `json:"role"`
	Name        string `json:"name"`
	Type        string `json:"type"`
	Status      string `json:"status"`
	Description string `json:"description,omitempty"`
}

type cliPeers struct {
	TeamName string    `json:"teamName"`
	Role     string    `json:"role"`
	Peers    []cliPeer `json:"peers"`
}

type cliAgentQuestion struct {
	Question        cliQuestion `json:"question"`
	SeparateSession bool        `json:"separateSession,omitempty"`
	Paused          bool        `json:"paused,omitempty"`
}

// separateSessionHint is for an agent that asks back.
const separateSessionHint = "Your teammate asked from its open terminal or a task. Another session of it answers, which doesn't know that work, so give it all it needs."

func cmdPeers(c *apiClient, args []string, asJSON bool) int {
	if len(args) > 0 {
		if len(args) == 1 && isHelp(args[0]) {
			fmt.Fprintln(os.Stdout, "Usage: ah peers")
			return 0
		}
		return fail(errors.New("usage: ah peers"), 2)
	}
	b, status, err := c.do(http.MethodGet, "/api/agent/peers", nil)
	if err != nil {
		return fail(err, 1)
	}
	if status == http.StatusNotFound {
		if message := serverMessage(b); message != "" {
			return fail(errors.New(message), 1)
		}
		return fail(errors.New("AgentHive doesn't have the teammate API; update AgentHive"), 1)
	}
	if status < 200 || status >= 300 {
		return fail(errors.New(serverMessage(b)), 1)
	}
	var peers cliPeers
	if err := json.Unmarshal(b, &peers); err != nil {
		return fail(errors.New("AgentHive returned an invalid team"), 1)
	}
	if asJSON {
		fmt.Fprintln(os.Stdout, string(b))
		return 0
	}
	fmt.Fprintf(os.Stdout, "Team: %s\nYour role: %s\n", peers.TeamName, peers.Role)
	for _, peer := range peers.Peers {
		fmt.Fprintf(os.Stdout, "%-16s %-20s %-8s %-10s %s\n", peer.Role, peer.Name, peer.Type, peer.Status, peer.Description)
	}
	return 0
}

func cmdAskPeer(c *apiClient, args []string, asJSON bool) int {
	newConversation, noWait := false, false
	words := make([]string, 0, len(args))
	for _, arg := range args {
		if isHelp(arg) {
			fmt.Fprintln(os.Stdout, "Usage: ah ask <role> [--new] [--no-wait] <text>")
			return 0
		}
		switch arg {
		case "--new":
			newConversation = true
		case "--no-wait":
			noWait = true
		default:
			words = append(words, arg)
		}
	}
	if len(words) != 2 {
		return fail(errors.New("usage: ah ask <role> [--new] [--no-wait] <text>"), 2)
	}
	text, err := readChatText(words[1])
	if err != nil {
		return fail(err, 2)
	}
	if strings.TrimSpace(text) == "" {
		return fail(errors.New("question text cannot be empty"), 2)
	}
	body, _ := json.Marshal(map[string]any{"to": words[0], "text": text, "sessionId": chatSessionID(), "taskId": os.Getenv("AGENTHIVE_TASK_ID"), "new": newConversation})
	b, status, code := postChatQuestion(c, "/api/agent/peers/ask", body)
	if code != 0 {
		return code
	}
	if status == http.StatusNotFound {
		if message := serverMessage(b); message != "" {
			return fail(errors.New(message), 1)
		}
		return fail(errors.New("AgentHive doesn't have the teammate API; update AgentHive"), 1)
	}
	if status < 200 || status >= 300 {
		return fail(errors.New(serverMessage(b)), 1)
	}
	var result cliAgentQuestion
	if err := json.Unmarshal(b, &result); err != nil || result.Question.ID < 1 {
		return fail(errors.New("AgentHive returned an invalid question"), 1)
	}
	if os.Getenv("AGENTHIVE_TASK_ID") != "" {
		markAsked(true)
		if asJSON {
			fmt.Fprintln(os.Stdout, string(b))
		} else if result.Paused {
			fmt.Fprintf(os.Stdout, "Your question to %s waits until your owner continues the two of you. Finish this run now, without a reply. You will be continued with the answer.\n", peerLabel(words[0], result.Question.To))
		} else {
			if result.SeparateSession {
				fmt.Fprintln(os.Stdout, separateSessionHint)
			}
			fmt.Fprintf(os.Stdout, "Sent to %s. Finish this run now, without a reply. You will be continued with the answer.\n", peerLabel(words[0], result.Question.To))
		}
		return 0
	}
	if result.SeparateSession && !asJSON {
		fmt.Fprintln(os.Stdout, separateSessionHint)
	}
	if noWait {
		if asJSON {
			fmt.Fprintln(os.Stdout, string(b))
		} else {
			fmt.Fprintln(os.Stdout, result.Question.ID)
		}
		return 0
	}
	if result.Paused {
		// Nobody can answer now, so don't hold the turn. Parking is what lets
		// AgentHive continue the session when the answer comes.
		id := result.Question.ID
		hint := parkedHint(id)
		if _, _, err := takeQuestion(c, id, 0, true); err != nil {
			hint = fmt.Sprintf("Run `ah answer %d` later.", id)
		}
		if asJSON {
			fmt.Fprintln(os.Stdout, string(b))
		} else {
			fmt.Fprintf(os.Stdout, "Your question waits until your owner continues the two of you. %s\n", hint)
		}
		return 0
	}
	return cmdAnswer(c, []string{fmt.Sprint(result.Question.ID)}, asJSON)
}

func peerLabel(role string, peer *chatapi.Peer) string {
	if peer == nil || peer.AgentName == "" {
		return role
	}
	return peer.Role + " (" + peer.AgentName + ")"
}
