package dns

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"strings"
	"time"
)

// BaseURL is a driver's API base: def, or the test-only override in the
// environment variable env (NGITOOL_DNS_<KIND>_URL). The override exists
// so tests and the verification runs point a driver at an httptest
// server; it is not a user setting.
func BaseURL(env, def string) string {
	if v := os.Getenv(env); v != "" {
		return strings.TrimRight(v, "/")
	}
	return def
}

// api is the JSON-over-HTTPS client the DigitalOcean and Hetzner drivers
// share: a bearer token, a base URL, and the provider's error text.
type api struct {
	name  string // for errors
	base  string
	token string
	http  *http.Client
	// errText pulls the provider's message out of an error body.
	errText func(body []byte) string
}

func newAPI(name, base, token string, errText func([]byte) string) *api {
	return &api{name: name, base: base, token: token, http: &http.Client{Timeout: 20 * time.Second}, errText: errText}
}

func (a *api) do(ctx context.Context, method, route string, body, out any) error {
	var rd io.Reader
	if body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			return err
		}
		rd = bytes.NewReader(b)
	}
	req, err := http.NewRequestWithContext(ctx, method, a.base+route, rd)
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Bearer "+a.token)
	req.Header.Set("Accept", "application/json")
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	res, err := a.http.Do(req)
	if err != nil {
		return &Error{Provider: a.name, Msg: "could not reach the API: " + netText(err)}
	}
	defer res.Body.Close()
	data, _ := io.ReadAll(io.LimitReader(res.Body, 4<<20))
	if res.StatusCode >= 300 {
		msg := ""
		if a.errText != nil {
			msg = a.errText(data)
		}
		if msg == "" {
			msg = fmt.Sprintf("HTTP %d", res.StatusCode)
		} else {
			msg = fmt.Sprintf("%s (HTTP %d)", msg, res.StatusCode)
		}
		return &Error{Provider: a.name, Msg: msg + hintFor(a.name, res.StatusCode), Status: res.StatusCode}
	}
	if out != nil && len(bytes.TrimSpace(data)) > 0 {
		if err := json.Unmarshal(data, out); err != nil {
			return &Error{Provider: a.name, Msg: "unexpected answer: " + err.Error()}
		}
	}
	return nil
}

// isNotFound reports an HTTP 404 from the API.
func isNotFound(err error) bool {
	var e *Error
	return errors.As(err, &e) && e.Status == http.StatusNotFound
}

func hintFor(name string, code int) string {
	if code != http.StatusUnauthorized && code != http.StatusForbidden {
		return ""
	}
	switch name {
	case "Hetzner":
		return " — the hetzner kind uses the Hetzner Cloud API: create a project API token (Read & Write) in Hetzner Console; tokens of the old DNS Console (dns.hetzner.com) do not work"
	case "DigitalOcean":
		return " — a personal access token with write scope (or the domain:read/domain:update scopes)"
	}
	return ""
}

func netText(err error) string {
	var ue *url.Error
	if errors.As(err, &ue) {
		if ue.Timeout() {
			return "timeout"
		}
		return ue.Err.Error()
	}
	return err.Error()
}
