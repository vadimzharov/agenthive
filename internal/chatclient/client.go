// Package chatclient calls the private HTTPS chat service.
package chatclient

import (
	"bytes"
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/vadimzharov/agenthive/internal/chatapi"
)

type credentialLoader func() (string, []byte, error)
type Client struct {
	base   string
	loader credentialLoader
	mu     sync.Mutex
	secret string
	caPEM  []byte
	http   *http.Client
}

func New(base, secret string, caPEM []byte) (*Client, error) {
	c := NewRefreshing(base, func() (string, []byte, error) { return secret, caPEM, nil })
	if err := c.refresh(); err != nil {
		return nil, err
	}
	return c, nil
}

// NewRefreshing reloads the bearer secret and CA on every call, so rotated or regenerated Kubernetes Secrets take effect without an AgentHive restart.
func NewRefreshing(base string, load func() (string, []byte, error)) *Client {
	return &Client{base: strings.TrimRight(base, "/"), loader: load}
}
func (c *Client) refresh() error {
	secret, ca, err := c.loader()
	if err != nil {
		return err
	}
	roots := x509.NewCertPool()
	if !roots.AppendCertsFromPEM(ca) {
		return errors.New("invalid chat service CA")
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.http == nil || !bytes.Equal(c.caPEM, ca) {
		old := c.http
		c.http = &http.Client{Transport: &http.Transport{TLSClientConfig: &tls.Config{MinVersion: tls.VersionTLS12, RootCAs: roots}}}
		if old != nil {
			old.CloseIdleConnections()
		}
		c.caPEM = append(c.caPEM[:0], ca...)
	}
	c.secret = secret
	return nil
}

type payload struct {
	ID                   int64                        `json:"id"`
	Question             chatapi.NewQuestion          `json:"question"`
	Filter               chatapi.Filter               `json:"filter"`
	Take                 chatapi.Take                 `json:"take"`
	Answer               chatapi.Answer               `json:"answer"`
	Delivery             chatapi.DeliveryResult       `json:"delivery"`
	Settings             chatapi.Settings             `json:"settings"`
	AgentID              string                       `json:"agentId"`
	Name                 string                       `json:"name"`
	Owner                string                       `json:"owner"`
	WaitSeconds          int                          `json:"waitSeconds"`
	LinkCode             chatapi.LinkCode             `json:"linkCode"`
	Channel              string                       `json:"channel"`
	ThreadFilter         chatapi.ThreadFilter         `json:"threadFilter"`
	Message              chatapi.NewMessage           `json:"message"`
	ConversationID       int64                        `json:"conversationId"`
	Before               int64                        `json:"before"`
	Limit                int                          `json:"limit"`
	RunID                string                       `json:"runId"`
	RunUpdate            chatapi.RunUpdate            `json:"runUpdate"`
	RunResult            chatapi.RunResult            `json:"runResult"`
	RunWaitSeconds       int                          `json:"runWaitSeconds"`
	ItemID               int64                        `json:"itemId"`
	Directory            []chatapi.DirectoryAgent     `json:"directory"`
	ConversationSettings chatapi.ConversationSettings `json:"conversationSettings"`
	AgentQuestion        chatapi.NewAgentQuestion     `json:"agentQuestion"`
	Teams                []chatapi.TeamAgents         `json:"teams"`
	AsOf                 time.Time                    `json:"asOf"`
}
type result struct {
	Result   json.RawMessage   `json:"result"`
	Error    string            `json:"error"`
	Question *chatapi.Question `json:"question"`
}

// maxResponse fits a page of the longest entries: 200 of 16 KiB, as JSON.
const maxResponse = 32 << 20

func (c *Client) call(ctx context.Context, path string, in, out any) error {
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	body, _ := json.Marshal(in)
	for attempt := 0; attempt < 2; attempt++ {
		if err := c.refresh(); err != nil {
			return chatapi.ErrUnavailable
		}
		c.mu.Lock()
		secret, hc := c.secret, c.http
		c.mu.Unlock()
		req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.base+path, bytes.NewReader(body))
		if err != nil {
			return chatapi.ErrUnavailable
		}
		req.Header.Set("Authorization", "Bearer "+secret)
		req.Header.Set("Content-Type", "application/json")
		resp, err := hc.Do(req)
		if err != nil {
			if attempt == 0 && isTLSCertificateError(err) {
				continue
			}
			return chatapi.ErrUnavailable
		}
		if resp.StatusCode == http.StatusUnauthorized && attempt == 0 {
			io.Copy(io.Discard, resp.Body)
			resp.Body.Close()
			continue
		}
		if resp.StatusCode >= 400 {
			var e result
			_ = json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&e)
			resp.Body.Close()
			if e.Question != nil && out != nil {
				b, _ := json.Marshal(e.Question)
				_ = json.Unmarshal(b, out)
			}
			switch resp.StatusCode {
			case 404:
				if e.Error == "" {
					return chatapi.ErrUnavailable
				}
				switch e.Error {
				case chatapi.ErrConversationNotFound.Error():
					return chatapi.ErrConversationNotFound
				case chatapi.ErrMessageNotFound.Error():
					return chatapi.ErrMessageNotFound
				case chatapi.ErrRunNotFound.Error():
					return chatapi.ErrRunNotFound
				default:
					return chatapi.ErrNotFound
				}
			case 409:
				if e.Error == chatapi.ErrNotBetweenAgents.Error() {
					return chatapi.ErrNotBetweenAgents
				}
				if e.Error == chatapi.ErrRunActive.Error() {
					return chatapi.ErrRunActive
				}
				if e.Error == chatapi.ErrNotWaiting.Error() {
					return chatapi.ErrNotWaiting
				}
				if e.Question != nil {
					return &alreadyAnswered{q: *e.Question}
				}
				return chatapi.ErrAlreadyAnswered
			case 410:
				if e.Error == chatapi.ErrConversationClosed.Error() {
					return chatapi.ErrConversationClosed
				}
				return chatapi.ErrClosed
			case 429:
				if e.Error == chatapi.ErrTooManyWaiting.Error() {
					return chatapi.ErrTooManyWaiting
				}
				if e.Error == chatapi.ErrTooManyMessages.Error() {
					return chatapi.ErrTooManyMessages
				}
				if strings.Contains(e.Error, "unanswered") {
					return chatapi.ErrTooManyOpen
				}
				return chatapi.ErrTooManyPerHour
			case 400:
				return chatapi.ErrInvalid
			default:
				return chatapi.ErrUnavailable
			}
		}
		defer resp.Body.Close()
		var result result
		if err = json.NewDecoder(io.LimitReader(resp.Body, maxResponse)).Decode(&result); err != nil {
			return chatapi.ErrUnavailable
		}
		if out != nil {
			if err = json.Unmarshal(result.Result, out); err != nil {
				return fmt.Errorf("decode chat response: %w", err)
			}
		}
		return nil
	}
	return chatapi.ErrUnavailable
}
func isTLSCertificateError(err error) bool {
	return strings.Contains(strings.ToLower(err.Error()), "x509:") || strings.Contains(strings.ToLower(err.Error()), "certificate")
}

type alreadyAnswered struct{ q chatapi.Question }

func (e *alreadyAnswered) Error() string              { return chatapi.ErrAlreadyAnswered.Error() }
func (e *alreadyAnswered) Unwrap() error              { return chatapi.ErrAlreadyAnswered }
func (e *alreadyAnswered) Question() chatapi.Question { return e.q }
func (c *Client) Ask(ctx context.Context, q chatapi.NewQuestion) (chatapi.Question, error) {
	var x chatapi.Question
	err := c.call(ctx, "/v1/ask", payload{Question: q}, &x)
	return x, err
}
func (c *Client) Get(ctx context.Context, id int64) (chatapi.Question, error) {
	var x chatapi.Question
	err := c.call(ctx, "/v1/get", payload{ID: id}, &x)
	return x, err
}
func (c *Client) List(ctx context.Context, f chatapi.Filter) (chatapi.Page, error) {
	var x chatapi.Page
	err := c.call(ctx, "/v1/list", payload{Filter: f}, &x)
	return x, err
}
func (c *Client) CountOpen(ctx context.Context, o string) (int, error) {
	var x int
	err := c.call(ctx, "/v1/count-open", payload{Owner: o}, &x)
	return x, err
}
func (c *Client) Take(ctx context.Context, id int64, t chatapi.Take) (chatapi.Question, error) {
	var x chatapi.Question
	err := c.call(ctx, "/v1/take", payload{ID: id, Take: t}, &x)
	return x, err
}
func (c *Client) AnswerQuestion(ctx context.Context, id int64, a chatapi.Answer) (chatapi.Question, error) {
	var x chatapi.Question
	err := c.call(ctx, "/v1/answer", payload{ID: id, Answer: a}, &x)
	return x, err
}
func (c *Client) Close(ctx context.Context, id int64) (chatapi.Question, error) {
	var x chatapi.Question
	err := c.call(ctx, "/v1/close", payload{ID: id}, &x)
	return x, err
}
func (c *Client) Redeliver(ctx context.Context, id int64) (chatapi.Question, error) {
	var x chatapi.Question
	err := c.call(ctx, "/v1/redeliver", payload{ID: id}, &x)
	return x, err
}
func (c *Client) Deliveries(ctx context.Context, w time.Duration) ([]chatapi.Question, error) {
	var x []chatapi.Question
	err := c.call(ctx, "/v1/deliveries", payload{WaitSeconds: int(w / time.Second)}, &x)
	return x, err
}
func (c *Client) Delivered(ctx context.Context, id int64, d chatapi.DeliveryResult) error {
	return c.call(ctx, "/v1/delivered", payload{ID: id, Delivery: d}, nil)
}
func (c *Client) UpdateAgent(ctx context.Context, id, n, o string) error {
	return c.call(ctx, "/v1/update-agent", payload{AgentID: id, Name: n, Owner: o}, nil)
}
func (c *Client) DeleteAgent(ctx context.Context, id string) error {
	return c.call(ctx, "/v1/delete-agent", payload{AgentID: id}, nil)
}
func (c *Client) GetSettings(ctx context.Context) (chatapi.Settings, error) {
	var x chatapi.Settings
	err := c.call(ctx, "/v1/settings", payload{}, &x)
	return x, err
}
func (c *Client) PutSettings(ctx context.Context, s chatapi.Settings) error {
	return c.call(ctx, "/v1/settings?write=true", payload{Settings: s}, nil)
}
func (c *Client) Agents(ctx context.Context) ([]chatapi.Agent, error) {
	var x []chatapi.Agent
	err := c.call(ctx, "/v1/agents", payload{}, &x)
	return x, err
}
func (c *Client) Export(ctx context.Context, w io.Writer) error {
	ctx, cancel := context.WithTimeout(ctx, 10*time.Minute)
	defer cancel()
	for attempt := 0; attempt < 2; attempt++ {
		if err := c.refresh(); err != nil {
			return chatapi.ErrUnavailable
		}
		c.mu.Lock()
		hc, secret := c.http, c.secret
		c.mu.Unlock()
		req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.base+"/v1/export", nil)
		if err != nil {
			return chatapi.ErrUnavailable
		}
		req.Header.Set("Authorization", "Bearer "+secret)
		resp, err := hc.Do(req)
		if err != nil {
			if attempt == 0 && isTLSCertificateError(err) {
				continue
			}
			return chatapi.ErrUnavailable
		}
		if resp.StatusCode == http.StatusUnauthorized && attempt == 0 {
			io.Copy(io.Discard, resp.Body)
			resp.Body.Close()
			continue
		}
		if resp.StatusCode != http.StatusOK {
			resp.Body.Close()
			return chatapi.ErrUnavailable
		}
		data, err := io.ReadAll(io.LimitReader(resp.Body, 256<<20))
		resp.Body.Close()
		if err != nil {
			return err
		}
		lines := bytes.Split(bytes.TrimSpace(data), []byte("\n"))
		var footer struct {
			Type string `json:"type"`
		}
		if len(lines) == 0 || json.Unmarshal(lines[len(lines)-1], &footer) != nil || footer.Type != "complete" {
			return errors.New("incomplete chat export")
		}
		_, err = w.Write(data)
		return err
	}
	return chatapi.ErrUnavailable
}
func (c *Client) Import(ctx context.Context, r io.Reader) error {
	ctx, cancel := context.WithTimeout(ctx, 10*time.Minute)
	defer cancel()
	data, err := io.ReadAll(io.LimitReader(r, 256<<20+1))
	if err != nil || len(data) > 256<<20 {
		return chatapi.ErrInvalid
	}
	for attempt := 0; attempt < 2; attempt++ {
		if err := c.refresh(); err != nil {
			return chatapi.ErrUnavailable
		}
		c.mu.Lock()
		hc, secret := c.http, c.secret
		c.mu.Unlock()
		req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.base+"/v1/import", bytes.NewReader(data))
		if err != nil {
			return chatapi.ErrUnavailable
		}
		req.Header.Set("Authorization", "Bearer "+secret)
		resp, err := hc.Do(req)
		if err != nil {
			if attempt == 0 && isTLSCertificateError(err) {
				continue
			}
			return chatapi.ErrUnavailable
		}
		if resp.StatusCode == http.StatusUnauthorized && attempt == 0 {
			io.Copy(io.Discard, resp.Body)
			resp.Body.Close()
			continue
		}
		resp.Body.Close()
		if resp.StatusCode >= 300 {
			return chatapi.ErrInvalid
		}
		return nil
	}
	return chatapi.ErrUnavailable
}
func (c *Client) String() string { u, _ := url.Parse(c.base); return u.Host }

var _ chatapi.Service = (*Client)(nil)

func (c *Client) PutLinkCode(ctx context.Context, code chatapi.LinkCode) error {
	return c.call(ctx, "/v1/link-code", payload{LinkCode: code}, nil)
}
func (c *Client) Links(ctx context.Context, owner string) ([]chatapi.ChannelLink, error) {
	var out []chatapi.ChannelLink
	err := c.call(ctx, "/v1/links", payload{Owner: owner}, &out)
	return out, err
}
func (c *Client) UnlinkOwner(ctx context.Context, channel, owner string) (chatapi.ChannelLink, error) {
	var out chatapi.ChannelLink
	err := c.call(ctx, "/v1/unlink", payload{Channel: channel, Owner: owner}, &out)
	return out, err
}

var _ chatapi.ChannelService = (*Client)(nil)

func (c *Client) TelegramStatus(ctx context.Context) (string, string, string, string, error) {
	var out struct {
		BotUsername      string `json:"botUsername"`
		State            string `json:"state"`
		Error            string `json:"error"`
		TokenFingerprint string `json:"tokenFingerprint"`
	}
	err := c.call(ctx, "/v1/telegram-status", payload{}, &out)
	return out.BotUsername, out.State, out.Error, out.TokenFingerprint, err
}
