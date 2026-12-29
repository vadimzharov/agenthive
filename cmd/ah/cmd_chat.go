package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"strconv"
	"time"

	"github.com/vadimzharov/agenthive/internal/chatapi"
)

var chatWaitLimit = 10 * time.Minute
var chatPollInterval = chatapi.MaxWait
var chatRetryDelay = time.Second

const chatWakeCheckFile = "/etc/agenthive/chat/wake-check.sh"

var errChatSessionClosed = errors.New("the session that asked is closed")

type cliQuestion struct {
	ID     int64           `json:"id"`
	Status chatapi.Status  `json:"status"`
	Answer *chatapi.Answer `json:"answer,omitempty"`
}

func cmdAsk(c *apiClient, args []string, asJSON bool) int {
	noWait := false
	words := make([]string, 0, len(args))
	for _, arg := range args {
		if arg == "--no-wait" {
			noWait = true
		} else {
			words = append(words, arg)
		}
	}
	if len(words) != 2 || words[0] != "owner" {
		return fail(errors.New("usage: ah ask owner [--no-wait] <text>"), 2)
	}
	text, err := readChatText(words[1])
	if err != nil {
		return fail(err, 2)
	}
	question, code := askOwner(c, chatapi.KindQuestion, text)
	if code != 0 {
		return code
	}
	if noWait {
		fmt.Fprintln(os.Stdout, question.ID)
		return 0
	}
	return cmdAnswer(c, []string{strconv.FormatInt(question.ID, 10)}, asJSON)
}

func cmdTell(c *apiClient, args []string, asJSON bool) int {
	if len(args) != 2 || args[0] != "owner" {
		return fail(errors.New("usage: ah tell owner <text>"), 2)
	}
	text, err := readChatText(args[1])
	if err != nil {
		return fail(err, 2)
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
	body, _ := json.Marshal(map[string]string{"kind": string(kind), "text": text, "sessionId": chatSessionID(), "taskId": os.Getenv("AGENTHIVE_TASK_ID")})
	var b []byte
	for {
		var status int
		var err error
		b, status, err = c.do(http.MethodPost, "/api/agent/questions", body)
		if err == nil && status < 500 {
			if status < 200 || status >= 300 {
				return cliQuestion{}, fail(fmt.Errorf("%s", serverMessage(b)), 1)
			}
			break
		}
		time.Sleep(chatRetryDelay)
	}
	var q cliQuestion
	if err := json.Unmarshal(b, &q); err != nil || q.ID < 1 {
		return cliQuestion{}, fail(errors.New("AgentHive returned an invalid question"), 1)
	}
	return q, 0
}

func cmdAnswer(c *apiClient, args []string, asJSON bool) int {
	background := false
	words := make([]string, 0, len(args))
	for _, arg := range args {
		if arg == "--background" {
			background = true
		} else {
			words = append(words, arg)
		}
	}
	if len(words) != 1 {
		return fail(errors.New("usage: ah answer <number> [--background]"), 2)
	}
	id, err := strconv.ParseInt(words[0], 10, 64)
	if err != nil || id < 1 {
		return fail(errors.New("question number must be a positive integer"), 2)
	}
	deadline := time.Now().Add(chatWaitLimit)
	for {
		if err := checkChatSession(); errors.Is(err, errChatSessionClosed) {
			fmt.Fprintln(os.Stdout, "The session that asked was closed. The answer will continue it in its own tab. Nothing to do here.")
			return 0
		} else if err != nil {
			return fail(fmt.Errorf("check the session that asked: %w", err), 1)
		}
		wait := chatPollInterval
		park := false
		if !background {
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
			time.Sleep(chatRetryDelay)
			continue
		}
		if err != nil {
			return fail(err, 1)
		}
		if q.Answer != nil {
			if asJSON {
				b, _ := json.Marshal(q)
				fmt.Fprintln(os.Stdout, string(b))
			} else {
				fmt.Fprintln(os.Stdout, q.Answer.Text)
			}
			return 0
		}
		if q.Status == chatapi.StatusClosed {
			fmt.Fprintln(os.Stdout, "Your owner dismissed this question. No answer was sent.")
			return 0
		}
		if park {
			if os.Getenv("AGENTHIVE_SESSION_ENV") == "" {
				fmt.Fprintf(os.Stdout, "Your owner hasn't answered question %d yet. Your owner will tell you when the answer is there. Then run: ah answer %d\n", id, id)
			} else {
				fmt.Fprintf(os.Stdout, "Your owner hasn't answered question %d yet. End your turn now. You will be continued in this session with the answer.\n", id)
			}
			return 0
		}
	}
}

func takeQuestion(c *apiClient, id int64, wait time.Duration, park bool) (cliQuestion, bool, error) {
	body, _ := json.Marshal(map[string]any{"waitSeconds": int(wait.Seconds()), "park": park})
	b, status, err := c.doWithTimeout(http.MethodPost, "/api/agent/questions/"+strconv.FormatInt(id, 10)+"/take", body, chatapi.MaxWait+10*time.Second)
	if err != nil || status >= 500 {
		return cliQuestion{}, true, nil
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
		return errors.New("the session ID environment variable is empty")
	}
	path := os.Getenv("AGENTHIVE_WAKE_CHECK_FILE")
	if path == "" {
		path = chatWakeCheckFile
	}
	if _, err := os.Stat(path); err != nil {
		return err
	}
	cmd := exec.Command("/bin/sh", path)
	cmd.Env = append(os.Environ(), "AGENTHIVE_WAKE_SESSION="+os.Getenv(name))
	err := cmd.Run()
	var exitErr *exec.ExitError
	if errors.As(err, &exitErr) && exitErr.ExitCode() == 3 {
		return errChatSessionClosed
	}
	return err
}

func readChatText(arg string) (string, error) {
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
