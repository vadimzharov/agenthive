package instances

import (
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/vadimzharov/agenthive/api/v1alpha1"
	"github.com/vadimzharov/agenthive/internal/capabilityseeds"
	"sigs.k8s.io/yaml"
)

func TestTelegramSkillHelperUsesCurlConfigAndReportsFailure(t *testing.T) {
	var definition v1alpha1.AgentCapability
	for _, seed := range capabilityseeds.Seeds() {
		if seed.ID == "telegram" {
			if err := yaml.Unmarshal([]byte(seed.YAML), &definition); err != nil {
				t.Fatal(err)
			}
		}
	}
	if definition.Spec.Skill == nil {
		t.Fatal("Telegram skill missing from seed")
	}
	content := definition.Spec.Skill.Content
	start, end := strings.Index(content, "```sh\n"), strings.Index(content, "\n```")
	if start >= 0 {
		closing := strings.Index(content[start+len("```sh\n"):], "\n```")
		end = -1
		if closing >= 0 {
			end = start + len("```sh\n") + closing
		}
	}
	if start < 0 || end < start {
		t.Fatalf("skill shell helper block missing (start=%d end=%d around=%q)", start, end, content[max(0, start-70):min(len(content), start+50)])
	}
	helper := content[start+len("```sh\n") : end]
	curlPath, err := exec.LookPath("curl")
	if err != nil {
		t.Fatal(err)
	}
	tmp := t.TempDir()
	argsPath := filepath.Join(tmp, "curl-args")
	args := "#!/bin/sh\nprintf '%s\\n' \"$*\" >> \"$CURL_ARGS_FILE\"\nexec \"$CURL_REAL\" \"$@\"\n"
	bin := filepath.Join(tmp, "bin")
	if err := os.Mkdir(bin, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(bin, "curl"), []byte(args), 0700); err != nil {
		t.Fatal(err)
	}
	message, caption := "", ""
	status := http.StatusOK
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !strings.HasPrefix(r.URL.Path, "/botTEST_TOKEN/") {
			t.Errorf("request path omitted configured token")
		}
		if r.Method == http.MethodPost {
			_ = r.ParseMultipartForm(1024 * 1024)
			_ = r.ParseForm()
			message = r.FormValue("text")
			caption = r.FormValue("caption")
		}
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(status)
		if status == http.StatusTooManyRequests {
			_, _ = w.Write([]byte(`{"ok":false,"description":"Too Many Requests","parameters":{"retry_after":17}}`))
			return
		}
		_, _ = w.Write([]byte(`{"ok":true,"description":"sent"}`))
	}))
	defer server.Close()
	helper = strings.ReplaceAll(helper, "https://api.telegram.org", server.URL)
	photo, document := filepath.Join(tmp, "photo.png"), filepath.Join(tmp, "report.txt")
	_ = os.WriteFile(photo, []byte("image"), 0600)
	_ = os.WriteFile(document, []byte("report"), 0600)
	run := func(call string) (string, error) {
		cmd := exec.Command("sh", "-c", helper+"\n"+call)
		cmd.Env = append(os.Environ(), "TELEGRAM_BOT_TOKEN=TEST_TOKEN", "TELEGRAM_CHAT_ID=42", "AGENTHIVE_AGENT_NAME=agent-7", "PATH="+bin+":"+os.Getenv("PATH"), "CURL_ARGS_FILE="+argsPath, "CURL_REAL="+curlPath)
		out, err := cmd.CombinedOutput()
		if strings.Contains(string(out), "TEST_TOKEN") {
			t.Fatalf("token appeared in helper output: %s", out)
		}
		return string(out), err
	}
	if out, err := run("telegram_message 'hello & goodbye'"); err != nil || strings.TrimSpace(out) != "ok\nsent" {
		t.Fatalf("message output=%q err=%v", out, err)
	}
	if message != "From: agent-7\nhello & goodbye" {
		t.Fatalf("message body=%q", message)
	}
	if out, err := run("telegram_photo '" + photo + "'"); err != nil || strings.TrimSpace(out) != "ok\nsent" {
		t.Fatalf("photo output=%q err=%v", out, err)
	}
	if caption != "From: agent-7" {
		t.Fatalf("photo caption=%q", caption)
	}
	if out, err := run("telegram_document '" + document + "' 'Report'"); err != nil || strings.TrimSpace(out) != "ok\nsent" {
		t.Fatalf("document output=%q err=%v", out, err)
	}
	if caption != "From: agent-7\nReport" {
		t.Fatalf("document caption=%q", caption)
	}
	if out, err := run("telegram_document '" + document + "'"); err != nil || strings.TrimSpace(out) != "ok\nsent" {
		t.Fatalf("document without caption output=%q err=%v", out, err)
	}
	if caption != "From: agent-7" {
		t.Fatalf("document without caption=%q", caption)
	}
	cmd := exec.Command("sh", "-c", helper+"\ntelegram_photo '"+photo+"' 'Picture'")
	for _, env := range os.Environ() {
		if !strings.HasPrefix(env, "AGENTHIVE_AGENT_NAME=") {
			cmd.Env = append(cmd.Env, env)
		}
	}
	cmd.Env = append(cmd.Env, "TELEGRAM_BOT_TOKEN=TEST_TOKEN", "TELEGRAM_CHAT_ID=42", "PATH="+bin+":"+os.Getenv("PATH"), "CURL_ARGS_FILE="+argsPath, "CURL_REAL="+curlPath)
	if out, err := cmd.CombinedOutput(); err != nil || strings.TrimSpace(string(out)) != "ok\nsent" {
		t.Fatalf("photo without agent name output=%q err=%v", out, err)
	}
	if caption != "From: unknown agent\nPicture" {
		t.Fatalf("photo without agent name caption=%q", caption)
	}
	status = http.StatusTooManyRequests
	if out, err := run("telegram_message 'retry later'"); err == nil || !strings.Contains(out, "retry_after=17") || !strings.Contains(out, "Too Many Requests") {
		t.Fatalf("429 output=%q err=%v", out, err)
	}
	argv, err := os.ReadFile(argsPath)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(argv), "TEST_TOKEN") {
		t.Fatalf("token appeared in curl process arguments: %s", argv)
	}
}
