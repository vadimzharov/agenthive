package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/vadimzharov/agenthive/internal/chatapi"
)

var chatWaitLimit = 10 * time.Minute
var chatAskWaitLimit = 2 * time.Minute
var chatPollInterval = chatapi.MaxWait
var chatRetryDelay = time.Second
var chatRetryMaxDelay = 30 * time.Second

const chatWakeCheckFile = "/etc/agenthive/chat/wake-check.sh"

var errChatSessionClosed = errors.New("the session that asked is closed")

type cliQuestion struct {
	ID     int64           `json:"id"`
	Status chatapi.Status  `json:"status"`
	Answer *chatapi.Answer `json:"answer,omitempty"`
	To     *chatapi.Peer   `json:"to,omitempty"`
}

const (
	askUsage    = "ah ask owner [--no-wait] <text> | ah ask <role> [--new] [--no-wait] <text>"
	answerUsage = "ah answer <number> [--background]"
	tellUsage   = "ah tell owner <text>"
)

func cmdAsk(c *apiClient, args []string, asJSON bool) int {
	noWait := false
	firstCommand := ""
	words := make([]string, 0, len(args))
	for _, arg := range args {
		if isHelp(arg) {
			fmt.Fprintln(os.Stdout, "Usage: "+askUsage)
			return 0
		}
		if arg == "--no-wait" || arg == "--new" {
			if arg == "--new" {
				words = append(words, arg)
			}
		} else {
			if firstCommand == "" {
				firstCommand = arg
			}
			words = append(words, arg)
		}
		if arg == "--no-wait" {
			noWait = true
		}
	}
	if firstCommand != "owner" {
		return cmdAskPeer(c, args, asJSON)
	}
	ownerWords := make([]string, 0, len(words))
	for _, word := range words {
		if word != "--new" {
			ownerWords = append(ownerWords, word)
		}
	}
	if len(ownerWords) != 2 || ownerWords[0] != "owner" {
		return fail(errors.New("usage: "+askUsage), 2)
	}
	text, err := readChatText(ownerWords[1])
	if err != nil {
		return fail(err, 2)
	}
	if strings.TrimSpace(text) == "" {
		return fail(errors.New("question text cannot be empty"), 2)
	}
	question, code := askOwner(c, chatapi.KindQuestion, text)
	if code != 0 {
		return code
	}
	markAsked(true)
	if noWait {
		fmt.Fprintln(os.Stdout, question.ID)
		if chatNeedsBackgroundWait() {
			fmt.Fprintln(os.Stderr, backgroundWaitHint(question.ID))
		}
		return 0
	}
	return cmdAnswerWithMode(c, []string{strconv.FormatInt(question.ID, 10)}, asJSON, false)
}

// markAsked tells the runner of a conversation's run that the run may end
// without a reply, because it waits for the owner's answer.
func markAsked(open bool) {
	file := os.Getenv("AGENTHIVE_ASKED_FILE")
	switch {
	case file == "":
	case open:
		_ = os.WriteFile(file, nil, 0o600)
	default:
		_ = os.Remove(file)
	}
}

func cmdTell(c *apiClient, args []string, asJSON bool) int {
	if slices.ContainsFunc(args, isHelp) {
		fmt.Fprintln(os.Stdout, "Usage: "+tellUsage)
		return 0
	}
	if len(args) != 2 || args[0] != "owner" {
		return fail(errors.New("usage: "+tellUsage), 2)
	}
	text, err := readChatText(args[1])
	if err != nil {
		return fail(err, 2)
	}
	if strings.TrimSpace(text) == "" {
		return fail(errors.New("note text cannot be empty"), 2)
	}
	question, code := askOwner(c, chatapi.KindNote, text)
	if code != 0 {
		return code
	}
	if asJSON {
		b, _ := json.Marshal(question)
		fmt.Fprintln(os.Stdout, string(b))
	} else {
		fmt.Fprintf(os.Stdout, "Note %d sent to your owner.\n", question.ID)
	}
	return 0
}

func askOwner(c *apiClient, kind chatapi.Kind, text string) (cliQuestion, int) {
	if strings.TrimSpace(text) == "" {
		return cliQuestion{}, fail(errors.New("text cannot be empty"), 2)
	}
	body, _ := json.Marshal(map[string]string{"kind": string(kind), "text": text, "sessionId": chatSessionID(), "taskId": os.Getenv("AGENTHIVE_TASK_ID")})
	b, status, code := postChatQuestion(c, "/api/agent/questions", body)
	if code != 0 {
		return cliQuestion{}, code
	}
	if status < 200 || status >= 300 {
		return cliQuestion{}, fail(errors.New(serverMessage(b)), 1)
	}
	var q cliQuestion
	if err := json.Unmarshal(b, &q); err != nil || q.ID < 1 {
		return cliQuestion{}, fail(errors.New("AgentHive returned an invalid question"), 1)
	}
	return q, 0
}

func postChatQuestion(c *apiClient, path string, body []byte) ([]byte, int, int) {
	deadline := time.Now().Add(chatAskWaitLimit)
	delay := chatRetryDelay
	lastReason := "service did not become available"
	for {
		b, status, err := c.do(http.MethodPost, path, body)
		if err == nil && status >= 200 && status < 300 {
			return b, status, 0
		}
		if err == nil && status < 500 {
			return b, status, 0
		}
		if err != nil && !errors.Is(err, syscall.ECONNREFUSED) && status != http.StatusServiceUnavailable {
			return nil, 0, fail(fmt.Errorf("the question may have been sent; check Chat before asking again: %w", err), 1)
		}
		if err == nil && status != http.StatusServiceUnavailable {
			return nil, 0, fail(fmt.Errorf("the question may have been sent; check Chat before asking again: %s", serverMessage(b)), 1)
		}
		if err != nil {
			lastReason = err.Error()
		} else {
			lastReason = serverMessage(b)
		}
		left := time.Until(deadline)
		if left <= 0 {
			return nil, 0, fail(fmt.Errorf("Chat isn't available: %s", lastReason), 1)
		}
		if delay > left {
			delay = left
		}
		time.Sleep(delay)
		delay = nextChatRetryDelay(delay)
	}
}

func cmdAnswer(c *apiClient, args []string, asJSON bool) int {
	return cmdAnswerWithMode(c, args, asJSON, os.Getenv("AGENTHIVE_TASK_ID") != "")
}

// cmdAnswerWithMode waits for an answer. With lookFirst, the first request
// returns at once: only the reply tells whether the question went to a
// teammate, and a task never waits for one.
func cmdAnswerWithMode(c *apiClient, args []string, asJSON, lookFirst bool) int {
	background := false
	words := make([]string, 0, len(args))
	for _, arg := range args {
		if isHelp(arg) {
			fmt.Fprintln(os.Stdout, "Usage: "+answerUsage)
			return 0
		}
		if arg == "--background" {
			background = true
		} else {
			words = append(words, arg)
		}
	}
	if len(words) != 1 {
		return fail(errors.New("usage: "+answerUsage), 2)
	}
	id, err := strconv.ParseInt(words[0], 10, 64)
	if err != nil || id < 1 {
		return fail(errors.New("question number must be a positive integer"), 2)
	}
	deadline := time.Now().Add(chatWaitLimit)
	delay := chatRetryDelay
	lastFailure := ""
	for {
		if err := checkChatSession(); errors.Is(err, errChatSessionClosed) {
			fmt.Fprintln(os.Stdout, "The session that asked was closed. The answer will continue it in its own tab. Nothing to do here.")
			return 0
		}
		wait := chatPollInterval
		park := false
		if lookFirst {
			wait = 0
		} else if !background {
			left := time.Until(deadline)
			if left <= wait {
				if left < 0 {
					left = 0
				}
				wait, park = left, true
			}
		}
		q, retry, err := takeQuestion(c, id, wait, park)
		if retry {
			lastFailure = err.Error()
			if !background && time.Until(deadline) <= 0 {
				return fail(fmt.Errorf("Chat isn't available: %s", lastFailure), 1)
			}
			if !background {
				delay = min(delay, time.Until(deadline))
			}
			if delay > 0 {
				time.Sleep(delay)
			}
			delay = nextChatRetryDelay(delay)
			continue
		}
		if err != nil {
			return fail(err, 1)
		}
		lastFailure = ""
		lookFirst = false
		delay = chatRetryDelay
		if q.Answer != nil || q.Status == chatapi.StatusClosed {
			markAsked(false)
		}
		if q.Answer != nil {
			if asJSON {
				b, _ := json.Marshal(q)
				fmt.Fprintln(os.Stdout, string(b))
			} else if q.Answer.Failed {
				peer := "teammate"
				if q.To != nil {
					peer = peerLabel(q.To.Role, q.To)
				}
				fmt.Fprintf(os.Stdout, "No answer from %s: %s You can continue without it.\n", peer, q.Answer.Text)
			} else {
				fmt.Fprintln(os.Stdout, q.Answer.Text)
			}
			return 0
		}
		if q.To != nil && os.Getenv("AGENTHIVE_TASK_ID") != "" {
			fmt.Fprintf(os.Stdout, "Sent to %s. Finish this run now, without a reply. You will be continued with the answer.\n", q.To.Role)
			return 0
		}
		if q.Status == chatapi.StatusClosed {
			fmt.Fprintln(os.Stdout, "Your owner dismissed this question. No answer was sent.")
			return 0
		}
		if park {
			answerer := "Your owner"
			if q.To != nil {
				answerer = "Your teammate " + peerLabel(q.To.Role, q.To)
			}
			if os.Getenv("AGENTHIVE_TASK_ID") != "" {
				fmt.Fprintf(os.Stdout, "%s hasn't answered question %d yet. End this run now. The answer starts the next run of this conversation.\n", answerer, id)
			} else if chatNeedsBackgroundWait() {
				fmt.Fprintf(os.Stdout, "%s hasn't answered question %d yet. %s\n", answerer, id, backgroundWaitHint(id))
			} else if os.Getenv("AGENTHIVE_SESSION_ENV") == "" {
				fmt.Fprintf(os.Stdout, "%s hasn't answered question %d yet. Run `ah answer %d` later.\n", answerer, id, id)
			} else {
				fmt.Fprintf(os.Stdout, "%s hasn't answered question %d yet. End your turn now. You will be continued in this session with the answer.\n", answerer, id)
			}
			return 0
		}
	}
}

func takeQuestion(c *apiClient, id int64, wait time.Duration, park bool) (cliQuestion, bool, error) {
	body, _ := json.Marshal(map[string]any{"waitSeconds": int(wait.Seconds()), "park": park})
	b, status, err := c.doWithTimeout(http.MethodPost, "/api/agent/questions/"+strconv.FormatInt(id, 10)+"/take", body, chatapi.MaxWait+10*time.Second)
	if err != nil || status >= 500 {
		if err != nil {
			return cliQuestion{}, true, err
		}
		return cliQuestion{}, true, fmt.Errorf("HTTP %d: %s", status, serverMessage(b))
	}
	if status < 200 || status >= 300 {
		return cliQuestion{}, false, fmt.Errorf("%s", serverMessage(b))
	}
	var q cliQuestion
	if err := json.Unmarshal(b, &q); err != nil {
		return cliQuestion{}, false, err
	}
	return q, false, nil
}

// chatNeedsBackgroundWait reports whether AgentHive can't send an answer to
// this agent's open session. Then only a waiting command continues it.
func chatNeedsBackgroundWait() bool { return os.Getenv("AGENTHIVE_SESSION_WAIT") == "background" }

func backgroundWaitHint(id int64) string {
	return fmt.Sprintf("Start this as a background command now, then go on or end your turn: ah answer %d --background\nIt continues this session with the answer. Without it, the answer can't reach you.", id)
}

func chatSessionID() string {
	name := os.Getenv("AGENTHIVE_SESSION_ENV")
	if name == "" {
		return ""
	}
	return os.Getenv(name)
}

func checkChatSession() error {
	name := os.Getenv("AGENTHIVE_SESSION_ENV")
	if name == "" {
		return nil
	}
	if os.Getenv(name) == "" {
		return nil
	}
	path := os.Getenv("AGENTHIVE_WAKE_CHECK_FILE")
	if path == "" {
		path = chatWakeCheckFile
	}
	if _, err := os.Stat(path); err != nil {
		return nil
	}
	cmd := exec.Command("/bin/sh", path)
	cmd.Env = append(os.Environ(), "AGENTHIVE_WAKE_SESSION="+os.Getenv(name))
	err := cmd.Run()
	var exitErr *exec.ExitError
	if errors.As(err, &exitErr) && exitErr.ExitCode() == 3 {
		return errChatSessionClosed
	}
	return nil
}

func nextChatRetryDelay(delay time.Duration) time.Duration {
	if delay <= 0 {
		return chatRetryDelay
	}
	return min(delay*2, chatRetryMaxDelay)
}

func isHelp(arg string) bool { return arg == "-h" || arg == "--help" }

func readChatText(arg string) (string, error) {
	if strings.HasPrefix(arg, "--") && !strings.ContainsAny(arg, " \t\n") {
		return "", fmt.Errorf("unknown option %s", arg)
	}
	if arg != "-" {
		if len([]byte(arg)) > chatapi.MaxTextBytes {
			return "", errors.New("text is longer than 16 KiB")
		}
		return arg, nil
	}
	b, err := io.ReadAll(io.LimitReader(os.Stdin, chatapi.MaxTextBytes+1))
	if err != nil {
		return "", err
	}
	if len(b) > chatapi.MaxTextBytes {
		return "", errors.New("text is longer than 16 KiB")
	}
	return string(b), nil
}
