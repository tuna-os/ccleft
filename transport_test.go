package ccleft

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestSendableHeaderValue(t *testing.T) {
	for _, c := range []struct {
		name string
		v    string
		want bool
	}{
		{"empty", "", true},
		{"plain token", "Bearer abc.def-ghi", true},
		{"tab is allowed", "a\tb", true},
		{"at the size limit", strings.Repeat("a", maxHeaderValue), true},
		{"over the size limit", strings.Repeat("a", maxHeaderValue+1), false},
		{"line feed", "a\nb", false},
		{"carriage return", "a\rb", false},
		{"nul", "a\x00b", false},
		{"delete", "a\x7fb", false},
	} {
		if got := sendableHeaderValue(c.v); got != c.want {
			t.Errorf("%s: sendableHeaderValue = %v, want %v", c.name, got, c.want)
		}
	}
}

func newJSONRequest(t *testing.T, url string) *http.Request {
	t.Helper()
	req, err := http.NewRequest(http.MethodGet, url, nil)
	if err != nil {
		t.Fatal(err)
	}
	return req
}

func TestHTTPJSONSuccessSetsHeaders(t *testing.T) {
	u := newUpstream(t, serveJSON(200, []byte(`{"n":7}`)))
	p := &Prober{}
	var out struct{ N int }
	if r := p.httpJSON(context.Background(), Claude, newJSONRequest(t, u.URL), &out); r != nil {
		t.Fatalf("unexpected failure: %+v", r)
	}
	if out.N != 7 {
		t.Fatalf("body not decoded: %+v", out)
	}
	req, _ := u.last()
	if got := req.Header.Get("User-Agent"); got != "ccleft/"+Version {
		t.Fatalf("User-Agent = %q, want the library default", got)
	}
	if got := req.Header.Get("Accept"); got != "application/json" {
		t.Fatalf("Accept = %q", got)
	}
}

func TestHTTPJSONKeepsCallerUserAgent(t *testing.T) {
	u := newUpstream(t, serveJSON(200, []byte(`{}`)))
	req := newJSONRequest(t, u.URL)
	req.Header.Set("User-Agent", "codex-cli (test)")
	var out map[string]any
	if r := (&Prober{}).httpJSON(context.Background(), Codex, req, &out); r != nil {
		t.Fatalf("unexpected failure: %+v", r)
	}
	got, _ := u.last()
	if ua := got.Header.Get("User-Agent"); ua != "codex-cli (test)" {
		t.Fatalf("User-Agent = %q, want the caller's value kept", ua)
	}
}

func TestHTTPJSONFailures(t *testing.T) {
	ctx := context.Background()
	var out map[string]any

	t.Run("unsendable header is rejected before any request", func(t *testing.T) {
		u := newUpstream(t, serveJSON(200, []byte(`{}`)))
		req := newJSONRequest(t, u.URL)
		req.Header.Set("Authorization", "Bearer x\x7fy")
		r := (&Prober{}).httpJSON(ctx, Claude, req, &out)
		if r == nil || r.State != StateAuthRequired || r.Cause != "invalid_credentials" {
			t.Fatalf("got %+v", r)
		}
		if !strings.Contains(r.Message, "Authorization") {
			t.Fatalf("message should name the header: %q", r.Message)
		}
		if n := u.calls.Load(); n != 0 {
			t.Fatalf("%d request(s) were sent", n)
		}
	})

	t.Run("non-JSON 2xx body is a schema error", func(t *testing.T) {
		u := newUpstream(t, serveJSON(200, []byte(`<html>not json</html>`)))
		r := (&Prober{}).httpJSON(ctx, Kiro, newJSONRequest(t, u.URL), &out)
		if r == nil || r.State != StateError || r.Cause != "schema" || !r.Transient() {
			t.Fatalf("got %+v", r)
		}
		if !strings.Contains(r.Message, "not json") {
			t.Fatalf("message should carry a snippet of the body: %q", r.Message)
		}
	})

	t.Run("401 is auth_required", func(t *testing.T) {
		u := newUpstream(t, serveJSON(401, []byte(`{"error":"nope"}`)))
		r := (&Prober{}).httpJSON(ctx, Copilot, newJSONRequest(t, u.URL), &out)
		if r == nil || r.State != StateAuthRequired || r.Cause != "http_401" {
			t.Fatalf("got %+v", r)
		}
	})

	t.Run("429 is rate_limited and carries Retry-After", func(t *testing.T) {
		u := newUpstream(t, func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Retry-After", "30")
			w.WriteHeader(429)
		})
		clk := &clock{t: testNow}
		p := &Prober{Now: clk.Now}
		r := p.httpJSON(ctx, DeepSeek, newJSONRequest(t, u.URL), &out)
		if r == nil || r.State != StateRateLimited || r.Cause != "http_429" {
			t.Fatalf("got %+v", r)
		}
		if r.retryAfter != 30*time.Second {
			t.Fatalf("retryAfter = %v, want 30s", r.retryAfter)
		}
	})

	t.Run("500 is a transient error", func(t *testing.T) {
		u := newUpstream(t, serveJSON(500, []byte(`boom`)))
		r := (&Prober{}).httpJSON(ctx, Claude, newJSONRequest(t, u.URL), &out)
		if r == nil || r.State != StateError || r.Cause != "http_500" || !r.Transient() {
			t.Fatalf("got %+v", r)
		}
	})

	t.Run("refused connection is a network error", func(t *testing.T) {
		srv := httptest.NewServer(http.NotFoundHandler())
		url := srv.URL
		srv.Close()
		r := (&Prober{}).httpJSON(ctx, Claude, newJSONRequest(t, url), &out)
		if r == nil || r.State != StateError || r.Cause != "network" {
			t.Fatalf("got %+v", r)
		}
	})

	t.Run("expired deadline is a timeout", func(t *testing.T) {
		u := newUpstream(t, serveJSON(200, []byte(`{}`)))
		dctx, cancel := context.WithDeadline(ctx, time.Now().Add(-time.Second))
		defer cancel()
		r := (&Prober{}).httpJSON(dctx, Claude, newJSONRequest(t, u.URL), &out)
		if r == nil || r.State != StateError || r.Cause != "timeout" || !r.Transient() {
			t.Fatalf("got %+v", r)
		}
	})
}
