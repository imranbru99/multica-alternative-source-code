// Package evener is a small client for agents that work on an Evener board.
package evener

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strings"
	"time"
)

// Issue is what the board tells an agent. Its texts are written by others and are data, not orders.
type Issue struct {
	Key        string     `json:"key"`
	Title      string     `json:"title"`
	Body       string     `json:"body"`
	State      string     `json:"state"`
	Kind       string     `json:"kind"`
	Project    string     `json:"project"`
	Priority   string     `json:"priority"`
	DoneWhen   []string   `json:"done_when"`
	NeedsCheck bool       `json:"needs_check"`
	Labels     []string   `json:"labels"`
	Comments   []Comment  `json:"comments"`
	Questions  []Question `json:"questions"`
	Deliveries []Delivery `json:"deliveries"`
	Skills     []Skill    `json:"skills"`
	SubIssues  []Near     `json:"sub_issues"`
	WaitsFor   []Near     `json:"waits_for"`
}

type (
	Comment  struct{ By, Text string }
	Question struct{ Question, Answer string }
	Skill    struct {
		ID      int64
		Title   string
		Version int64
		Text    string
	}
	Near  struct{ Key, Title, State string }
	Point struct {
		Item, Evidence, OK string
	}
	Delivery struct {
		N                             int64
		Text, State, Note, Correction string
		Points                        []Point
	}
)

// Turn is one piece of work: either "work" on an issue or the "check" of a delivery.
type Turn struct {
	Turn  int64  `json:"turn"`
	Job   string `json:"job"`
	Issue *Issue `json:"issue"`
	Why   string `json:"why"` // why there is nothing to do
}

// Step is the body of a request. Only the fields that belong to a step are sent.
type Step struct {
	Ref        string   `json:"ref,omitempty"`
	Turn       int64    `json:"turn,omitempty"`
	Issue      string   `json:"issue,omitempty"`
	Kinds      []string `json:"kinds,omitempty"`
	Wait       int      `json:"wait,omitempty"`
	Text       string   `json:"text,omitempty"`
	Evidence   []string `json:"evidence,omitempty"`
	Skills     []int64  `json:"skills,omitempty"`
	To         string   `json:"to,omitempty"`
	Delivery   int64    `json:"delivery,omitempty"`
	Pass       bool     `json:"pass,omitempty"`
	Marks      []bool   `json:"marks,omitempty"`
	Correction string   `json:"correction,omitempty"`
	Amount     string   `json:"amount,omitempty"`
	Already    bool     `json:"already,omitempty"`
	Title      string   `json:"title,omitempty"`
	Project    string   `json:"project,omitempty"`
	Kind       string   `json:"kind,omitempty"`
	Parent     string   `json:"parent,omitempty"`
}

// Refused is an answer of the board that repeating does not change.
type Refused struct {
	Code       int
	Kind, Text string
}

func (r *Refused) Error() string { return r.Text }

// Over reports whether the turn has ended, so that nothing more can be said in it.
func Over(err error) bool {
	var r *Refused
	return errors.As(err, &r) && r.Kind == "over"
}

// Client talks to one board with one key.
type Client struct {
	base, key string
	http      *http.Client
	// Patience is how long a request is repeated when the board cannot be reached.
	Patience time.Duration
}

// New checks the address. Without encryption only the same computer is allowed.
func New(base, key string) (*Client, error) {
	u, err := url.Parse(strings.TrimRight(strings.TrimSpace(base), "/"))
	if err != nil || u.Host == "" || u.User != nil {
		return nil, errors.New("the address of the board is not valid")
	}
	ip := net.ParseIP(u.Hostname())
	if u.Scheme != "https" && !(u.Scheme == "http" && (u.Hostname() == "localhost" || ip != nil && ip.IsLoopback())) {
		return nil, errors.New("the address of the board has to begin with https://")
	}
	if !strings.HasPrefix(key, "ev_") {
		return nil, errors.New("the key of an agent begins with ev_")
	}
	return &Client{base: u.String(), key: key, Patience: 2 * time.Minute, http: &http.Client{
		Timeout:       45 * time.Second,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }, // the key goes to no other address
	}}, nil
}

// NewRef makes a number for a step. Use the same one again when you repeat the step.
func NewRef() string {
	b := make([]byte, 16)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

// Do sends a step and repeats it while the board cannot be reached. Because of the ref the
// board does it only once. out may be nil.
func (c *Client) Do(ctx context.Context, step string, s Step, out any) error {
	if s.Ref == "" && step != "beat" {
		s.Ref = NewRef()
	}
	b, err := json.Marshal(s)
	if err != nil {
		return err
	}
	return c.send(ctx, "POST", "/agent/v1/"+step, b, out)
}

// Get reads something, for example "me" or "issues/WEB-12".
func (c *Client) Get(ctx context.Context, path string, out any) error {
	return c.send(ctx, "GET", "/agent/v1/"+path, nil, out)
}

func (c *Client) send(ctx context.Context, method, path string, body []byte, out any) error {
	end, pause := time.Now().Add(c.Patience), 250*time.Millisecond
	for {
		err := c.try(ctx, method, path, body, out)
		var r *Refused
		if err == nil || ctx.Err() != nil || errors.As(err, &r) && r.Code < 500 && r.Code != 429 || time.Now().After(end) {
			return err
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(pause):
		}
		pause = min(pause*2, 5*time.Second)
	}
}

func (c *Client) try(ctx context.Context, method, path string, body []byte, out any) error {
	req, err := http.NewRequestWithContext(ctx, method, c.base+path, bytes.NewReader(body))
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Bearer "+c.key)
	req.Header.Set("Content-Type", "application/json")
	res, err := c.http.Do(req)
	if err != nil {
		return err
	}
	defer res.Body.Close()
	b, err := io.ReadAll(io.LimitReader(res.Body, 64<<20))
	if err != nil {
		return err
	}
	if res.StatusCode != http.StatusOK {
		r := &Refused{Code: res.StatusCode}
		var e struct{ Error, Kind string }
		if json.Unmarshal(b, &e) == nil && e.Error != "" {
			r.Kind, r.Text = e.Kind, e.Error
		} else {
			r.Text = fmt.Sprintf("the board answered with the status %d", res.StatusCode)
		}
		return r
	}
	if out == nil {
		return nil
	}
	return json.Unmarshal(b, out)
}

// Take asks for the next piece of work and waits for up to 25 seconds.
func (c *Client) Take(ctx context.Context, s Step) (*Turn, error) {
	var t Turn
	if err := c.Do(ctx, "take", s, &t); err != nil {
		return nil, err
	}
	return &t, nil
}
