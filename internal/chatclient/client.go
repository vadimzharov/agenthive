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
	"time"

	"github.com/vadimzharov/agenthive/internal/chatapi"
)

type Client struct {
	base, secret string
	http         *http.Client
}

func New(base, secret string, caPEM []byte) (*Client, error) {
	roots := x509.NewCertPool()
	if !roots.AppendCertsFromPEM(caPEM) {
		return nil, errors.New("invalid chat service CA")
	}
	return &Client{base: strings.TrimRight(base, "/"), secret: secret, http: &http.Client{Transport: &http.Transport{TLSClientConfig: &tls.Config{MinVersion: tls.VersionTLS12, RootCAs: roots}}}}, nil
}

type payload struct {
	ID          int64                  `json:"id"`
	Question    chatapi.NewQuestion    `json:"question"`
	Filter      chatapi.Filter         `json:"filter"`
	Take        chatapi.Take           `json:"take"`
	Answer      chatapi.Answer         `json:"answer"`
	Delivery    chatapi.DeliveryResult `json:"delivery"`
	Settings    chatapi.Settings       `json:"settings"`
	AgentID     string                 `json:"agentId"`
	Name        string                 `json:"name"`
	Owner       string                 `json:"owner"`
	WaitSeconds int                    `json:"waitSeconds"`
}
type result struct {
	Result   json.RawMessage   `json:"result"`
	Error    string            `json:"error"`
	Question *chatapi.Question `json:"question"`
}

func (c *Client) call(ctx context.Context, path string, in, out any) error {
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	b, _ := json.Marshal(in)
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.base+path, bytes.NewReader(b))
	if err != nil {
		return chatapi.ErrUnavailable
	}
	req.Header.Set("Authorization", "Bearer "+c.secret)
	req.Header.Set("Content-Type", "application/json")
	resp, err := c.http.Do(req)
	if err != nil {
		return chatapi.ErrUnavailable
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 400 {
		var e result
		_ = json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&e)
		if e.Question != nil && out != nil {
			b, _ := json.Marshal(e.Question)
			_ = json.Unmarshal(b, out)
		}
		switch resp.StatusCode {
		case 404:
			return chatapi.ErrNotFound
		case 409:
			if e.Question != nil {
				return &alreadyAnswered{q: *e.Question}
			}
			return chatapi.ErrAlreadyAnswered
		case 410:
			return chatapi.ErrClosed
		case 429:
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
	var r result
	if err = json.NewDecoder(resp.Body).Decode(&r); err != nil {
		return chatapi.ErrUnavailable
	}
	if out != nil {
		if err = json.Unmarshal(r.Result, out); err != nil {
			return fmt.Errorf("decode chat response: %w", err)
		}
	}
	return nil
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
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.base+"/v1/export", nil)
	if err != nil {
		return chatapi.ErrUnavailable
	}
	req.Header.Set("Authorization", "Bearer "+c.secret)
	resp, err := c.http.Do(req)
	if err != nil {
		return chatapi.ErrUnavailable
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return chatapi.ErrUnavailable
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, 256<<20))
	if err != nil {
		return err
	}
	lines := bytes.Split(bytes.TrimSpace(data), []byte("\n"))
	if len(lines) == 0 {
		return errors.New("incomplete chat export")
	}
	var footer struct {
		Type string `json:"type"`
	}
	if json.Unmarshal(lines[len(lines)-1], &footer) != nil || footer.Type != "complete" {
		return errors.New("incomplete chat export")
	}
	_, err = w.Write(data)
	return err
}
func (c *Client) Import(ctx context.Context, r io.Reader) error {
	ctx, cancel := context.WithTimeout(ctx, 10*time.Minute)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.base+"/v1/import", r)
	if err != nil {
		return chatapi.ErrUnavailable
	}
	req.Header.Set("Authorization", "Bearer "+c.secret)
	resp, err := c.http.Do(req)
	if err != nil {
		return chatapi.ErrUnavailable
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 300 {
		return chatapi.ErrInvalid
	}
	return nil
}
func (c *Client) String() string { u, _ := url.Parse(c.base); return u.Host }

var _ chatapi.Service = (*Client)(nil)
