// Package syncer keeps a local folder and the notes of one person on the server in step.
package syncer

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
)

// Client talks to the server with a device key.
type Client struct {
	Base, Key string
	HTTP      *http.Client
	Pause     time.Duration // wait before the first retry

	tag  string
	last []Remote
}

// Remote is a note as the server lists it.
type Remote struct {
	Path    string `json:"path"`
	Rev     int64  `json:"rev"`
	Hash    string `json:"hash"`
	Updated int64  `json:"updated_at"`
	Body    string `json:"body"`
}

// Me describes the device key.
type Me struct {
	Person, Workspace, Device, Folder, Account string
	Write                                      bool
}

// Conflict means that the note on the server is not the one this device has seen.
type Conflict struct{ Reason string }

func (c *Conflict) Error() string { return "the note was changed on the server (" + c.Reason + ")" }

// Refused means that the server does not accept this request, and trying again does not help.
type Refused struct {
	Status int
	Text   string
}

func (r *Refused) Error() string { return r.Text }

// NewClient checks the address. Without TLS only this computer may be used, because the key opens private notes.
func NewClient(base, key string, insecure bool) (*Client, error) {
	u, err := url.Parse(strings.TrimRight(strings.TrimSpace(base), "/"))
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" || u.User != nil || u.RawQuery != "" {
		return nil, errors.New("the server address looks like https://notes.example.com")
	}
	if h := u.Hostname(); u.Scheme == "http" && !insecure && h != "localhost" && (net.ParseIP(h) == nil || !net.ParseIP(h).IsLoopback()) {
		return nil, errors.New("use https:// so that nobody can read the key and the notes on the way (or -insecure in a network you trust)")
	}
	if !strings.HasPrefix(key, "dk_") {
		return nil, errors.New("a device key starts with dk_. Create one under Sync in the web app")
	}
	return &Client{Base: u.String(), Key: key, Pause: time.Second, HTTP: &http.Client{Timeout: time.Minute, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}}, nil
}

func (c *Client) call(x context.Context, method, path string, in, out any, head map[string]string) (*http.Response, error) {
	var body []byte
	if in != nil {
		var err error
		if body, err = json.Marshal(in); err != nil {
			return nil, err
		}
	}
	var last error
	for try := 0; try < 4; try++ {
		if try > 0 {
			select {
			case <-x.Done():
				return nil, x.Err()
			case <-time.After(c.Pause << (try - 1)):
			}
		}
		rq, err := http.NewRequestWithContext(x, method, c.Base+"/api/v1/sync/"+path, bytes.NewReader(body))
		if err != nil {
			return nil, err
		}
		rq.Header.Set("Authorization", "Bearer "+c.Key)
		if in != nil {
			rq.Header.Set("Content-Type", "application/json")
		}
		for k, v := range head {
			rq.Header.Set(k, v)
		}
		rs, err := c.HTTP.Do(rq)
		if err != nil {
			if x.Err() != nil {
				return nil, x.Err()
			}
			last = errors.New("the server cannot be reached")
			continue
		}
		raw, err := io.ReadAll(io.LimitReader(rs.Body, 256<<20))
		_ = rs.Body.Close()
		if err != nil {
			last = errors.New("the connection broke off")
			continue
		}
		if rs.StatusCode == 304 {
			return rs, nil
		}
		var e struct{ Error, Reason string }
		if rs.StatusCode != 200 {
			_ = json.Unmarshal(raw, &e)
			if e.Error == "" {
				e.Error = "the server answered with status " + strconv.Itoa(rs.StatusCode)
			}
		}
		switch {
		case rs.StatusCode == 200:
			if json.Unmarshal(raw, out) != nil {
				return nil, errors.New("the server sent an answer that is not JSON. Is the address right?")
			}
			return rs, nil
		case rs.StatusCode == 409:
			return nil, &Conflict{e.Reason}
		case rs.StatusCode == 429 || rs.StatusCode >= 500:
			last = errors.New(e.Error)
		default:
			return nil, &Refused{rs.StatusCode, Clean(e.Error)}
		}
	}
	return nil, last
}

// Me asks who the key belongs to.
func (c *Client) Me(x context.Context) (Me, error) {
	var m Me
	_, err := c.call(x, "GET", "me", nil, &m, nil)
	return m, err
}

// List returns all notes. When nothing changed, the server sends no list again.
func (c *Client) List(x context.Context) ([]Remote, error) {
	var out struct{ Notes []Remote }
	head := map[string]string{}
	if c.tag != "" {
		head["If-None-Match"] = c.tag
	}
	rs, err := c.call(x, "GET", "notes", nil, &out, head)
	if err != nil {
		return nil, err
	}
	if rs.StatusCode == 304 {
		return c.last, nil
	}
	if out.Notes == nil {
		return nil, errors.New("the server sent no list of notes")
	}
	c.tag, c.last = rs.Header.Get("ETag"), out.Notes
	return out.Notes, nil
}

// Get returns one note with its text.
func (c *Client) Get(x context.Context, p string) (Remote, error) {
	var r Remote
	_, err := c.call(x, "GET", "note?path="+url.QueryEscape(p), nil, &r, nil)
	return r, err
}

// Put saves a text that is based on the revision base.
func (c *Client) Put(x context.Context, p, body string, base int64, conflictOf string, modified time.Time) (Remote, error) {
	var r Remote
	in := map[string]any{"path": p, "base": base, "body": body}
	if conflictOf != "" {
		in["conflict_of"] = conflictOf
	}
	if !modified.IsZero() {
		in["modified"] = modified.Unix()
	}
	_, err := c.call(x, "PUT", "note", in, &r, nil)
	return r, err
}

// Delete moves a note to the trash of the server.
func (c *Client) Delete(x context.Context, p string, base int64) error {
	_, err := c.call(x, "DELETE", fmt.Sprintf("note?path=%s&base=%d", url.QueryEscape(p), base), nil, &struct{}{}, nil)
	return err
}

// Move renames a note.
func (c *Client) Move(x context.Context, from, to string, base int64) (Remote, error) {
	var r Remote
	_, err := c.call(x, "POST", "move", map[string]any{"from": from, "to": to, "base": base}, &r, nil)
	return r, err
}

// Passage is a found part of a note.
type Passage struct {
	Path, Title, Heading, Text string
	Line                       int
}

// Search finds passages.
func (c *Client) Search(x context.Context, q string) ([]Passage, error) {
	var out struct{ Passages []Passage }
	_, err := c.call(x, "GET", "search?q="+url.QueryEscape(q), nil, &out, nil)
	return out.Passages, err
}

// Ask answers a question from the notes.
func (c *Client) Ask(x context.Context, q string) (string, []Passage, error) {
	var out struct {
		Answer   string
		Passages []Passage
	}
	_, err := c.call(x, "POST", "ask", map[string]string{"question": q}, &out, nil)
	return out.Answer, out.Passages, err
}

// Capture adds a line to the daily note.
func (c *Client) Capture(x context.Context, text string) (string, error) {
	var out struct{ Path string }
	_, err := c.call(x, "POST", "capture", map[string]string{"text": text}, &out, nil)
	return out.Path, err
}

// Clean removes characters that could control a terminal.
func Clean(s string) string {
	return strings.Map(func(r rune) rune {
		if (r < 32 && r != '\n' && r != '\t') || (r >= 127 && r < 160) || (r >= 0x202a && r <= 0x202e) || (r >= 0x2066 && r <= 0x2069) {
			return -1
		}
		return r
	}, s)
}
