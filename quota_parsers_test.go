package ccleft

import (
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"
)

func decodeDeepSeek(t *testing.T, body string) deepSeekBalance {
	t.Helper()
	var b deepSeekBalance
	if err := json.Unmarshal([]byte(body), &b); err != nil {
		t.Fatal(err)
	}
	return b
}

func decodeCopilot(t *testing.T, body string) copilotUser {
	t.Helper()
	var u copilotUser
	if err := json.Unmarshal([]byte(body), &u); err != nil {
		t.Fatal(err)
	}
	return u
}

func TestParseDeepSeekBalance(t *testing.T) {
	tests := []struct {
		name      string
		body      string
		state     State
		cause     string
		windows   []string
		msgSubstr string
	}{
		{
			name:    "one currency in credit",
			body:    `{"balance_infos":[{"currency":"USD","total_balance":"3.50"}]}`,
			state:   StateOK,
			windows: []string{"balance:usd"},
		},
		{
			name:    "several currencies, one in credit, still serves",
			body:    `{"balance_infos":[{"currency":"CNY","total_balance":"0.00"},{"currency":"USD","total_balance":"5.00"}]}`,
			state:   StateOK,
			windows: []string{"balance:cny", "balance:usd"},
		},
		{
			name:    "several currencies, none in credit",
			body:    `{"balance_infos":[{"currency":"CNY","total_balance":"0.00"},{"currency":"USD","total_balance":"-1.00"}]}`,
			state:   StateExhausted,
			windows: []string{"balance:cny", "balance:usd"},
		},
		{
			name:      "is_available=false overrides a positive balance",
			body:      `{"is_available":false,"balance_infos":[{"currency":"USD","total_balance":"9.00"}]}`,
			state:     StateExhausted,
			windows:   []string{"balance:usd"},
			msgSubstr: "is_available=false",
		},
		{
			name:    "is_available=true leaves the balance verdict alone",
			body:    `{"is_available":true,"balance_infos":[{"currency":"USD","total_balance":"0"}]}`,
			state:   StateExhausted,
			windows: []string{"balance:usd"},
		},
		{
			name:    "missing currency is unknown, entry without total_balance is skipped",
			body:    `{"balance_infos":[{"total_balance":"2"},{"currency":"EUR"}]}`,
			state:   StateOK,
			windows: []string{"balance:unknown"},
		},
		{
			name:    "no usable balance_infos is a schema error, not headroom",
			body:    `{"balance_infos":[{"currency":"USD"}]}`,
			state:   StateError,
			cause:   "schema",
			windows: nil,
		},
		{
			name:    "empty object is a schema error",
			body:    `{}`,
			state:   StateError,
			cause:   "schema",
			windows: nil,
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			r := parseDeepSeekBalance(decodeDeepSeek(t, tc.body))
			if tc.cause == "" {
				// A parsed reading leaves State to be derived by the prober
				// unless the parser decided it; resolve it the same way.
				if r.State == "" {
					r.State = deriveState(r.Windows)
				}
			}
			if r.State != tc.state || r.Cause != tc.cause {
				t.Fatalf("state/cause = %s/%q, want %s/%q (%+v)", r.State, r.Cause, tc.state, tc.cause, r)
			}
			var ids []string
			for _, w := range r.Windows {
				ids = append(ids, w.ID)
			}
			if strings.Join(ids, ",") != strings.Join(tc.windows, ",") {
				t.Fatalf("windows = %v, want %v", ids, tc.windows)
			}
			if tc.msgSubstr != "" && !strings.Contains(r.Message, tc.msgSubstr) {
				t.Fatalf("message %q lacks %q", r.Message, tc.msgSubstr)
			}
		})
	}
}

func TestParseCopilotUserPercentOnlySnapshot(t *testing.T) {
	r := parseCopilotUser(decodeCopilot(t, `{
		"copilot_plan":"individual",
		"quota_reset_date":"2026-10-01",
		"quota_snapshots":{"premium_interactions":{"percent_remaining":25}}}`))
	w := findWindow(t, r, "premium_interactions")
	if w.Unit != UnitPercent || !approx(*w.UsedPct, 75) || !approx(*w.Remaining, 25) {
		t.Fatalf("window = %+v", w)
	}
	if w.ResetsAt == nil || w.ResetsAt.Format("2006-01-02") != "2026-10-01" || r.Plan != "individual" {
		t.Fatalf("reset/plan = %v %q", w.ResetsAt, r.Plan)
	}
}

func TestParseCopilotUserPrefersPreciseRemainingAndUTCReset(t *testing.T) {
	r := parseCopilotUser(decodeCopilot(t, `{
		"quota_reset_date":"2026-10-01",
		"quota_reset_date_utc":"2026-11-01T00:00:00.000Z",
		"quota_snapshots":{"premium_interactions":{"entitlement":300,"quota_remaining":10.5,"remaining":11}}}`))
	w := findWindow(t, r, "premium_interactions")
	if !approx(*w.Remaining, 10.5) || !approx(*w.Used, 289.5) || !approx(*w.Limit, 300) || w.Unit != UnitRequests {
		t.Fatalf("quota_remaining should win over the rounded remaining: %+v", w)
	}
	if w.ResetsAt == nil || w.ResetsAt.Format("2006-01-02") != "2026-11-01" {
		t.Fatalf("quota_reset_date_utc should win over quota_reset_date: %v", w.ResetsAt)
	}
}

func TestParseCopilotUserOverageIsReportedAndClamped(t *testing.T) {
	r := parseCopilotUser(decodeCopilot(t, `{
		"quota_snapshots":{"premium_interactions":{"entitlement":300,"quota_remaining":-4.2,"overage_permitted":true}}}`))
	w := findWindow(t, r, "premium_interactions")
	if !approx(*w.Remaining, -4.2) || !approx(*w.UsedPct, 100) || !approx(*w.RemainingPct, 0) {
		t.Fatalf("overage window = %+v", w)
	}
	if !w.Depleted() {
		t.Fatal("a window past its entitlement must count as depleted")
	}
	if !strings.Contains(r.Message, "premium_interactions: overage permitted") {
		t.Fatalf("message = %q", r.Message)
	}
}

func TestParseCopilotUserUnlimitedOnlyIsNotASchemaError(t *testing.T) {
	r := parseCopilotUser(decodeCopilot(t, `{
		"quota_snapshots":{"chat":{"unlimited":true},"ghost":null}}`))
	if r.State == StateError || r.Cause != "" {
		t.Fatalf("an unlimited-only account is a valid reading: %+v", r)
	}
	if len(r.Windows) != 0 || r.Message != "chat: unlimited" {
		t.Fatalf("windows/message = %+v %q", r.Windows, r.Message)
	}
}

func TestParseCopilotUserUnusableSnapshotIsSchemaError(t *testing.T) {
	r := parseCopilotUser(decodeCopilot(t, `{"quota_snapshots":{"premium_interactions":{}}}`))
	if r.State != StateError || r.Cause != "schema" {
		t.Fatalf("got %s/%q, want error/schema", r.State, r.Cause)
	}
	r = parseCopilotUser(decodeCopilot(t, `{}`))
	if r.State != StateError || r.Cause != "schema" {
		t.Fatalf("empty user: got %s/%q, want error/schema", r.State, r.Cause)
	}
}

func TestParseCopilotUserLimitedQuotasFallback(t *testing.T) {
	r := parseCopilotUser(decodeCopilot(t, `{
		"quota_reset_date":"2026-10-01",
		"limited_user_quotas":{"completions":1500,"chat":40,"orphan":7},
		"monthly_quotas":{"completions":2000,"chat":50}}`))
	if len(r.Windows) != 2 || r.Windows[0].ID != "chat" || r.Windows[1].ID != "completions" {
		t.Fatalf("want chat, completions in key order and no window for a quota with no monthly limit: %+v", r.Windows)
	}
	chat := r.Windows[0]
	if !approx(*chat.Used, 10) || !approx(*chat.Limit, 50) || !approx(*chat.Remaining, 40) {
		t.Fatalf("chat = %+v", chat)
	}
	if chat.ResetsAt == nil || chat.ResetsAt.Format("2006-01-02") != "2026-10-01" {
		t.Fatalf("with no limited_user_reset_date the reset falls back to quota_reset_date: %v", chat.ResetsAt)
	}

	r = parseCopilotUser(decodeCopilot(t, `{
		"quota_reset_date":"2026-10-01",
		"limited_user_reset_date":"2026-10-12",
		"limited_user_quotas":{"chat":40},
		"monthly_quotas":{"chat":50}}`))
	if got := r.Windows[0].ResetsAt; got == nil || got.Format("2006-01-02") != "2026-10-12" {
		t.Fatalf("limited_user_reset_date should win for free-tier quotas: %v", got)
	}
}

func TestCopilotTokenPrecedence(t *testing.T) {
	env := map[string]string{"GITHUB_TOKEN": "gh3", "GH_TOKEN": "gh2", "COPILOT_GITHUB_TOKEN": "gh1"}
	if tok, from := copilotToken(Source{Credentials: "explicit", Env: env}); tok != "explicit" || from != "override" {
		t.Fatalf("override = %q from %q", tok, from)
	}
	if tok, from := copilotToken(Source{Env: env}); tok != "gh1" || from != "COPILOT_GITHUB_TOKEN" {
		t.Fatalf("got %q from %q", tok, from)
	}
	delete(env, "COPILOT_GITHUB_TOKEN")
	if tok, from := copilotToken(Source{Env: env}); tok != "gh2" || from != "GH_TOKEN" {
		t.Fatalf("got %q from %q", tok, from)
	}
	delete(env, "GH_TOKEN")
	if tok, from := copilotToken(Source{Env: env}); tok != "gh3" || from != "GITHUB_TOKEN" {
		t.Fatalf("got %q from %q", tok, from)
	}
	// A blank or whitespace-only variable is not a token.
	if tok, _ := copilotToken(Source{Env: map[string]string{"GH_TOKEN": "  "}}); tok != "" {
		t.Fatalf("whitespace token = %q", tok)
	}
}

func TestCopilotTokenFiles(t *testing.T) {
	t.Run("apps.json skips other hosts and empty tokens, takes the first github.com key in order", func(t *testing.T) {
		home := t.TempDir()
		path := filepath.Join(home, ".config", "github-copilot", "apps.json")
		writeFile(t, path, `{
			"ghe.example.com:Iv1.a":{"oauth_token":"ghe_TOKEN"},
			"github.com:Iv1.b":{"oauth_token":""},
			"github.com:Iv1.d":{"oauth_token":"ghu_D"},
			"github.com:Iv1.c":{"oauth_token":"ghu_C"}}`)
		tok, from := copilotToken(Source{Home: home})
		if tok != "ghu_C" || from != path {
			t.Fatalf("got %q from %q", tok, from)
		}
	})
	t.Run("hosts.json is read when apps.json is absent", func(t *testing.T) {
		home := t.TempDir()
		path := filepath.Join(home, ".config", "github-copilot", "hosts.json")
		writeFile(t, path, `{"github.com":{"oauth_token":"ghu_HOSTS"}}`)
		if tok, from := copilotToken(Source{Home: home}); tok != "ghu_HOSTS" || from != path {
			t.Fatalf("got %q from %q", tok, from)
		}
	})
	t.Run("XDG_CONFIG_HOME replaces Home/.config", func(t *testing.T) {
		home, xdg := t.TempDir(), t.TempDir()
		writeFile(t, filepath.Join(home, ".config", "github-copilot", "apps.json"), `{"github.com:x":{"oauth_token":"from_home"}}`)
		writeFile(t, filepath.Join(xdg, "github-copilot", "apps.json"), `{"github.com:x":{"oauth_token":"from_xdg"}}`)
		if tok, _ := copilotToken(Source{Home: home, Env: map[string]string{"XDG_CONFIG_HOME": xdg}}); tok != "from_xdg" {
			t.Fatalf("got %q", tok)
		}
	})
	t.Run("GH_CONFIG_DIR locates gh hosts.yml", func(t *testing.T) {
		home, gh := t.TempDir(), t.TempDir()
		path := filepath.Join(gh, "hosts.yml")
		writeFile(t, path, "github.com:\n    oauth_token: gho_CUSTOM\n")
		tok, from := copilotToken(Source{Home: home, Env: map[string]string{"GH_CONFIG_DIR": gh}})
		if tok != "gho_CUSTOM" || from != path {
			t.Fatalf("got %q from %q", tok, from)
		}
	})
	t.Run("a malformed apps.json falls through to the next source", func(t *testing.T) {
		home := t.TempDir()
		writeFile(t, filepath.Join(home, ".config", "github-copilot", "apps.json"), `{not json`)
		writeFile(t, filepath.Join(home, ".config", "gh", "hosts.yml"), "github.com:\n    oauth_token: gho_NEXT\n")
		if tok, _ := copilotToken(Source{Home: home}); tok != "gho_NEXT" {
			t.Fatalf("got %q", tok)
		}
	})
	t.Run("nothing anywhere yields no token", func(t *testing.T) {
		if tok, from := copilotToken(Source{Home: t.TempDir()}); tok != "" || from != "" {
			t.Fatalf("got %q from %q", tok, from)
		}
		if tok, from := copilotToken(Source{}); tok != "" || from != "" {
			t.Fatalf("no home: got %q from %q", tok, from)
		}
	})
}

func TestCopilotDetect(t *testing.T) {
	home := t.TempDir()
	if copilotDetect(Source{Home: home}) {
		t.Fatal("empty home must not detect")
	}
	if copilotDetect(Source{}) {
		t.Fatal("no home and no XDG_CONFIG_HOME must not detect")
	}
	writeFile(t, filepath.Join(home, ".config", "gh", "hosts.yml"), "github.com:\n    oauth_token: gho_X\n")
	if copilotDetect(Source{Home: home}) {
		t.Fatal("a gh login alone is not a Copilot source")
	}
	writeFile(t, filepath.Join(home, ".config", "github-copilot", "hosts.json"), `{}`)
	if !copilotDetect(Source{Home: home}) {
		t.Fatal("github-copilot/hosts.json should detect")
	}
}
