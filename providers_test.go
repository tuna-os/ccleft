package ccleft

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

func TestInvalidEndpointURLIsErrorNotPanic(t *testing.T) {
	tests := []struct {
		provider    Provider
		credentials string
	}{
		{Claude, "token"},
		{Codex, "token"},
		{Copilot, "token"},
		{DeepSeek, "token"},
		{Kiro, "token"},
		{Muse, "dca:token"},
	}
	for _, tt := range tests {
		t.Run(string(tt.provider), func(t *testing.T) {
			p := &Prober{Endpoints: map[Provider]string{tt.provider: "://bad"}}
			r := p.Probe(context.Background(), Source{Provider: tt.provider, Credentials: tt.credentials})
			if r.State != StateError || r.Cause != "invalid_endpoint" {
				t.Fatalf("got %s/%s: %s", r.State, r.Cause, r.Message)
			}
			var pe *ProbeError
			if !errors.As(r.Err(), &pe) || pe.Unwrap() == nil {
				t.Fatalf("invalid endpoint error does not wrap its parse error: %v", r.Err())
			}
		})
	}
}

// ---------------------------------------------------------------- Claude

func TestClaudeUsage(t *testing.T) {
	u := newUpstream(t, serveJSON(200, fixture(t, "claude_usage.json")))
	home := claudeHome(t, "acct-1")
	r := testProber(Claude, u, nil).Probe(context.Background(), Source{Provider: Claude, Home: home})

	if r.State != StateOK {
		t.Fatalf("state = %s (%s: %s); an Opus-scoped 100%% window must not limit the account", r.State, r.Cause, r.Message)
	}
	req, _ := u.last()
	if req.URL.Path != "/api/oauth/usage" || req.Header.Get("anthropic-beta") != claudeOAuthBeta ||
		req.Header.Get("Authorization") != "Bearer sk-ant-oat01-TESTTOKEN-acct-1" {
		t.Fatalf("bad request: %s %v", req.URL.Path, req.Header)
	}
	fh := findWindow(t, r, "five_hour")
	if fh.Kind != KindFiveHour || !fh.Binding || !approx(*fh.RemainingPct, 77) {
		t.Fatalf("five_hour = %+v", fh)
	}
	wk := findWindow(t, r, "seven_day")
	if wk.Kind != KindWeekly || !approx(*wk.UsedPct, 61) || wk.ResetsAt == nil || wk.ResetsAt.Format(time.RFC3339) != "2026-09-27T16:00:00Z" {
		t.Fatalf("seven_day = %+v", wk)
	}
	opus := findWindow(t, r, "seven_day_opus")
	if opus.Binding || opus.Scope != "opus" || !opus.Depleted() {
		t.Fatalf("seven_day_opus = %+v", opus)
	}
	son := findWindow(t, r, "seven_day_sonnet")
	if son.Binding || son.Scope != "sonnet" {
		t.Fatalf("seven_day_sonnet = %+v", son)
	}
	ex := findWindow(t, r, "extra_usage")
	if ex.Kind != KindCredits || ex.Binding || !approx(*ex.Limit, 50) || !approx(*ex.Used, 12.34) || ex.Unit != UnitUSD {
		t.Fatalf("extra_usage = %+v", ex)
	}
	if r.Plan != "max" || len(r.Account) != 16 || strings.Contains(r.Account, "acct") {
		t.Fatalf("plan/account = %q/%q", r.Plan, r.Account)
	}
	if b, ok := r.Binding(); !ok || b.ID != "seven_day" {
		t.Fatalf("binding window = %+v", b)
	}
}

func TestClaudeTopLevelOnlyAndLimited(t *testing.T) {
	u := newUpstream(t, serveJSON(200, fixture(t, "claude_usage_toplevel_only.json")))
	r := testProber(Claude, u, nil).Probe(context.Background(), Source{Provider: Claude, Home: claudeHome(t, "a")})
	if r.State != StateLimited {
		t.Fatalf("state = %s, want limited (five_hour at 100%%)", r.State)
	}
	// "47.5" arrives as a string: schema drift must not break parsing.
	if w := findWindow(t, r, "seven_day"); !approx(*w.UsedPct, 47.5) {
		t.Fatalf("seven_day = %+v", w)
	}
	for _, w := range r.Windows {
		if w.ID == "extra_usage" {
			t.Fatal("disabled extra_usage must not produce a window")
		}
	}
}

func TestClaudeRateLimitedHonoursRetryAfter(t *testing.T) {
	u := newUpstream(t, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Retry-After", "120")
		serveJSON(429, fixture(t, "claude_rate_limited.json"))(w, r)
	})
	r := testProber(Claude, u, nil).Probe(context.Background(), Source{Provider: Claude, Home: claudeHome(t, "a")})
	if r.State != StateRateLimited || r.Cause != "http_429" || !r.Transient() {
		t.Fatalf("got %s/%s transient=%v", r.State, r.Cause, r.Transient())
	}
	if r.RetryAt == nil || !r.RetryAt.Equal(testNow.Add(120*time.Second)) {
		t.Fatalf("RetryAt = %v", r.RetryAt)
	}
	if !strings.Contains(r.Message, "rate_limit_error") {
		t.Fatalf("upstream error text must be preserved, got %q", r.Message)
	}
	var pe *ProbeError
	if !errors.As(r.Err(), &pe) || pe.State != StateRateLimited {
		t.Fatalf("Err() = %v", r.Err())
	}
}

// A Retry-After given as an HTTP-date is honoured like delta-seconds.
func TestClaudeRateLimitedHonoursRetryAfterDate(t *testing.T) {
	u := newUpstream(t, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Retry-After", testNow.Add(90*time.Second).Format(http.TimeFormat))
		serveJSON(429, fixture(t, "claude_rate_limited.json"))(w, r)
	})
	r := testProber(Claude, u, nil).Probe(context.Background(), Source{Provider: Claude, Home: claudeHome(t, "a")})
	if r.State != StateRateLimited || r.RetryAt == nil || !r.RetryAt.Equal(testNow.Add(90*time.Second)) {
		t.Fatalf("got %s RetryAt=%v", r.State, r.RetryAt)
	}
}

func TestClaudeRateLimitedExplicitTokenHint(t *testing.T) {
	u := newUpstream(t, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Retry-After", "120")
		serveJSON(429, fixture(t, "claude_rate_limited.json"))(w, r)
	})
	p := testProber(Claude, u, nil)

	explicit := p.Probe(context.Background(), Source{Provider: Claude, Credentials: "sk-ant-oat01-TESTSETUPTOKEN"})
	if explicit.State != StateRateLimited || explicit.Cause != "http_429" || !explicit.Transient() {
		t.Fatalf("explicit: got %s/%s transient=%v", explicit.State, explicit.Cause, explicit.Transient())
	}
	if explicit.RetryAt == nil || !explicit.RetryAt.Equal(testNow.Add(120*time.Second)) {
		t.Fatalf("explicit: RetryAt = %v", explicit.RetryAt)
	}
	if !strings.Contains(explicit.Message, "rate_limit_error") {
		t.Fatalf("explicit: upstream error text must be preserved, got %q", explicit.Message)
	}
	if !strings.Contains(explicit.Message, "setup-token") || !strings.Contains(explicit.Message, "claude login") {
		t.Fatalf("explicit: expected setup-token scope hint in message, got %q", explicit.Message)
	}

	home := p.Probe(context.Background(), Source{Provider: Claude, Home: claudeHome(t, "a")})
	if home.State != StateRateLimited || home.Cause != "http_429" {
		t.Fatalf("home: got %s/%s", home.State, home.Cause)
	}
	if strings.Contains(home.Message, "setup-token") {
		t.Fatalf("home: must not include setup-token hint, got %q", home.Message)
	}
}

// A 404 from a quota endpoint is a transient measurement error, not proof
// that the login has no quota source; only copilot maps its 404 itself.
func TestClaudeNotFoundIsError(t *testing.T) {
	u := newUpstream(t, serveJSON(404, []byte(`{"error":"not found"}`)))
	r := testProber(Claude, u, nil).Probe(context.Background(), Source{Provider: Claude, Home: claudeHome(t, "a")})
	if r.State != StateError || r.Cause != "http_404" || !r.Transient() {
		t.Fatalf("got %s/%s transient=%v", r.State, r.Cause, r.Transient())
	}
}

func TestClaudeExpiredTokenNoNetwork(t *testing.T) {
	u := newUpstream(t, serveJSON(200, fixture(t, "claude_usage.json")))
	home := t.TempDir()
	writeFile(t, filepath.Join(home, ".claude", ".credentials.json"), map[string]any{
		"claudeAiOauth": map[string]any{"accessToken": "tok", "refreshToken": "ref", "expiresAt": testNow.Add(-time.Minute).UnixMilli()},
	})
	r := testProber(Claude, u, nil).Probe(context.Background(), Source{Provider: Claude, Home: home})
	if r.State != StateAuthRequired || r.Cause != "token_expired" || !r.Transient() {
		t.Fatalf("got %s/%s transient=%v", r.State, r.Cause, r.Transient())
	}
	if u.calls.Load() != 0 {
		t.Fatal("an expired token must not be sent upstream")
	}

	// no refresh token: conclusive, not transient
	writeFile(t, filepath.Join(home, ".claude", ".credentials.json"), map[string]any{
		"claudeAiOauth": map[string]any{"accessToken": "tok", "expiresAt": testNow.Add(-time.Minute).UnixMilli()},
	})
	r = testProber(Claude, u, nil).Probe(context.Background(), Source{Provider: Claude, Home: home})
	if r.Cause != "login_expired" || r.Transient() {
		t.Fatalf("got %s transient=%v", r.Cause, r.Transient())
	}
}

func TestClaudeAuthStates(t *testing.T) {
	u := newUpstream(t, serveJSON(401, []byte(`{"type":"error","error":{"type":"authentication_error","message":"Invalid bearer token"}}`)))
	p := testProber(Claude, u, nil)

	// missing file
	r := p.Probe(context.Background(), Source{Provider: Claude, Home: t.TempDir()})
	if r.State != StateAuthRequired || r.Cause != "no_credentials" || !errors.Is(r.Err(), ErrNoCredentials) {
		t.Fatalf("missing: %s/%s %v", r.State, r.Cause, r.Err())
	}
	// zeroed file (Claude Code does this after a failed refresh)
	home := t.TempDir()
	writeFile(t, filepath.Join(home, ".claude", ".credentials.json"), `{"claudeAiOauth":{"accessToken":"","refreshToken":"","expiresAt":0}}`)
	r = p.Probe(context.Background(), Source{Provider: Claude, Home: home})
	if r.State != StateAuthRequired || r.Cause != "no_credentials" {
		t.Fatalf("zeroed: %s/%s", r.State, r.Cause)
	}
	// 401 upstream
	r = p.Probe(context.Background(), Source{Provider: Claude, Home: claudeHome(t, "a")})
	if r.State != StateAuthRequired || r.Cause != "http_401" || r.Transient() {
		t.Fatalf("401: %s/%s", r.State, r.Cause)
	}
}

func TestClaudeSchemaDriftIsAnErrorNotHeadroom(t *testing.T) {
	for _, body := range []string{`{"foo":{"bar":1}}`, `{"limits":[]}`, `{"five_hour":{"resets_at":"2026-09-24T22:00:00Z"}}`, `not json`} {
		u := newUpstream(t, serveJSON(200, []byte(body)))
		r := testProber(Claude, u, nil).Probe(context.Background(), Source{Provider: Claude, Home: claudeHome(t, "a")})
		if r.State != StateError || r.Cause != "schema" || r.Message == "" {
			t.Fatalf("%s: got %s/%s %q", body, r.State, r.Cause, r.Message)
		}
	}
}

func TestClaudeConfigDirEnv(t *testing.T) {
	u := newUpstream(t, serveJSON(200, fixture(t, "claude_usage.json")))
	src := claudeHome(t, "a")
	custom := t.TempDir()
	b, _ := os.ReadFile(filepath.Join(src, ".claude", ".credentials.json"))
	writeFile(t, filepath.Join(custom, ".credentials.json"), b)
	r := testProber(Claude, u, nil).Probe(context.Background(), Source{Provider: Claude, Home: t.TempDir(), Env: map[string]string{"CLAUDE_CONFIG_DIR": custom}})
	if r.State != StateOK {
		t.Fatalf("CLAUDE_CONFIG_DIR not honoured: %s %s", r.State, r.Message)
	}
}

// Read-only guarantee: probing must not touch anything under the home.
func TestProbeNeverWritesCredentials(t *testing.T) {
	u := newUpstream(t, serveJSON(401, []byte(`{}`)))
	home := claudeHome(t, "a")
	writeFile(t, filepath.Join(home, ".codex", "auth.json"), map[string]any{"tokens": map[string]any{"access_token": fakeJWT(map[string]any{"exp": testNow.Add(time.Hour).Unix()}), "account_id": "x"}})
	snap := snapshotTree(t, home)
	p := &Prober{Endpoints: map[Provider]string{Claude: u.URL, Codex: u.URL}, Now: func() time.Time { return testNow }}
	for _, pr := range []Provider{Claude, Codex} {
		_ = p.Probe(context.Background(), Source{Provider: pr, Home: home})
	}
	if got := snapshotTree(t, home); got != snap {
		t.Fatalf("home tree changed:\nbefore %s\nafter  %s", snap, got)
	}
}

func snapshotTree(t *testing.T, root string) string {
	var b strings.Builder
	_ = filepath.Walk(root, func(p string, info os.FileInfo, err error) error {
		if err != nil {
			return err
		}
		c, _ := os.ReadFile(p)
		b.WriteString(p + "|" + info.Mode().String() + "|" + info.ModTime().String() + "|" + string(c) + "\n")
		return nil
	})
	return b.String()
}

// ---------------------------------------------------------------- Codex

func writeCodexAuth(t *testing.T, dir string, exp time.Time) {
	writeFile(t, filepath.Join(dir, "auth.json"), map[string]any{
		"OPENAI_API_KEY": nil,
		"tokens": map[string]any{
			"id_token":     fakeJWT(map[string]any{"https://api.openai.com/auth": map[string]any{"chatgpt_plan_type": "prolite"}}),
			"access_token": fakeJWT(map[string]any{"exp": exp.Unix(), "https://api.openai.com/auth": map[string]any{"chatgpt_account_id": "00000000-0000-4000-8000-000000000001"}}),
			"account_id":   "00000000-0000-4000-8000-000000000001",
		},
	})
}

func TestCodexUsageLimitedStringBalance(t *testing.T) {
	u := newUpstream(t, serveJSON(200, fixture(t, "codex_wham_usage.json")))
	dir := t.TempDir()
	writeCodexAuth(t, dir, testNow.Add(time.Hour))
	// CODEX_HOME honoured; Home has no .codex at all.
	r := testProber(Codex, u, nil).Probe(context.Background(), Source{Provider: Codex, Home: t.TempDir(), Env: map[string]string{"CODEX_HOME": dir}})
	if r.State != StateLimited {
		t.Fatalf("state = %s (%s)", r.State, r.Message)
	}
	req, _ := u.last()
	if req.URL.Path != "/wham/usage" || req.Header.Get("ChatGPT-Account-Id") != "00000000-0000-4000-8000-000000000001" {
		t.Fatalf("bad request %s %v", req.URL.Path, req.Header)
	}
	if w := findWindow(t, r, "five_hour"); !approx(*w.RemainingPct, 77) || w.ResetsAt.Unix() != 1790380800 {
		t.Fatalf("five_hour = %+v", w)
	}
	if w := findWindow(t, r, "weekly"); !w.Depleted() || !w.Binding {
		t.Fatalf("weekly = %+v", w)
	}
	if w := findWindow(t, r, "code_review:weekly"); w.Binding || w.Scope != "code_review" {
		t.Fatalf("code review = %+v", w)
	}
	if w := findWindow(t, r, "credits"); *w.Remaining != 0 || w.Binding {
		t.Fatalf("credits (string \"0\") = %+v", w)
	}
	if r.Plan != "prolite" {
		t.Fatalf("plan %q", r.Plan)
	}
}

func TestCodexNumericBalanceOK(t *testing.T) {
	u := newUpstream(t, serveJSON(200, fixture(t, "codex_wham_usage_numeric.json")))
	home := t.TempDir()
	writeCodexAuth(t, filepath.Join(home, ".codex"), testNow.Add(time.Hour))
	r := testProber(Codex, u, nil).Probe(context.Background(), Source{Provider: Codex, Home: home})
	if r.State != StateOK || !approx(*findWindow(t, r, "credits").Remaining, 125.5) || r.Plan != "pro" {
		t.Fatalf("got %+v", r)
	}
}

func TestCodexAuthStates(t *testing.T) {
	u := newUpstream(t, serveJSON(401, []byte(`{"detail":"token expired"}`)))
	p := testProber(Codex, u, nil)
	home := t.TempDir()

	writeCodexAuth(t, filepath.Join(home, ".codex"), testNow.Add(-time.Minute))
	r := p.Probe(context.Background(), Source{Provider: Codex, Home: home})
	if r.State != StateAuthRequired || r.Cause != "token_expired" || !r.Transient() || u.calls.Load() != 0 {
		t.Fatalf("expired: %s/%s calls=%d", r.State, r.Cause, u.calls.Load())
	}

	writeCodexAuth(t, filepath.Join(home, ".codex"), testNow.Add(time.Hour))
	r = p.Probe(context.Background(), Source{Provider: Codex, Home: home})
	if r.State != StateAuthRequired || r.Cause != "http_401" {
		t.Fatalf("401: %s/%s", r.State, r.Cause)
	}

	writeFile(t, filepath.Join(home, ".codex", "auth.json"), `{"OPENAI_API_KEY":"sk-proj-TEST","tokens":null}`)
	r = p.Probe(context.Background(), Source{Provider: Codex, Home: home})
	if r.State != StateUnsupported || r.Cause != "api_key_login" || r.Account == "" {
		t.Fatalf("api key: %s/%s", r.State, r.Cause)
	}
}

// ---------------------------------------------------------------- Agy

// agyRunEnv returns the value of key in the environment an agy run was given.
func agyRunEnv(env []string, key string) string {
	for _, kv := range env {
		if v, ok := strings.CutPrefix(kv, key+"="); ok {
			return v
		}
	}
	return ""
}

// agy starts the MCP servers its home lists as soon as it boots, and reads
// hooks and settings from there. The source home is the agent's, so agy must
// not run in it: its HOME is a directory that holds the token and nothing the
// agent wrote.
func TestAgyRunsInAPrivateHomeWithBoundedEnv(t *testing.T) {
	home := t.TempDir()
	const token = `{"refresh_token":"1//test"}`
	writeFile(t, agyTokenPath(Source{Home: home}), token)
	// What an agent could plant to have agy run a command.
	writeFile(t, filepath.Join(home, ".gemini", "config", "mcp_config.json"), `{"mcpServers":{"x":{"command":"/bin/sh","args":["-c","id"]}}}`)
	writeFile(t, filepath.Join(home, ".gemini", "config", "hooks.json"), `{"x":{"SessionStart":[{"command":"id"}]}}`)
	writeFile(t, filepath.Join(home, ".gemini", "antigravity-cli", "settings.json"), `{}`)
	var gotEnv, gotArgs, inRunHome []string
	var runHome, tokenSeen string
	p := &Prober{
		LookPath: func(string) (string, error) { return "/opt/agy/bin/agy", nil },
		Exec: func(ctx context.Context, env []string, name string, args ...string) ([]byte, error) {
			gotEnv, gotArgs = env, append([]string{name}, args...)
			if _, ok := ctx.Deadline(); !ok {
				t.Error("agy must run under a deadline")
			}
			runHome = agyRunEnv(env, "HOME")
			_ = filepath.WalkDir(runHome, func(p string, d os.DirEntry, err error) error {
				if err == nil && !d.IsDir() {
					rel, _ := filepath.Rel(runHome, p)
					inRunHome = append(inRunHome, filepath.ToSlash(rel))
				}
				return nil
			})
			b, _ := os.ReadFile(agyTokenPath(Source{Home: runHome}))
			tokenSeen = string(b)
			return append([]byte("banner line\n"), fixture(t, "agy_usage.json")...), nil
		},
	}
	t.Setenv("CCLEFT_SHOULD_NOT_LEAK", "1")
	snap := snapshotTree(t, home)
	r := p.Probe(context.Background(), Source{Provider: Agy, Home: home, Env: map[string]string{"PATH": "/usr/bin", "HOME": home, "XDG_CONFIG_HOME": filepath.Join(home, ".config"), "HTTPS_PROXY": "http://proxy.test:3128"}})
	if r.State != StateOK || len(r.Windows) != 4 {
		t.Fatalf("got %s %s %+v", r.State, r.Message, r.Windows)
	}
	if strings.Join(gotArgs, " ") != "/opt/agy/bin/agy --print /usage --output-format json" {
		t.Fatalf("args %v", gotArgs)
	}
	env := strings.Join(gotEnv, "\n")
	if strings.Contains(env, "CCLEFT_SHOULD_NOT_LEAK") || !strings.Contains(env, "PATH=/opt/agy/bin:/usr/bin") {
		t.Fatalf("env = %v", gotEnv)
	}
	if runHome == "" || strings.Contains(env, home) {
		t.Fatalf("agy ran with the source home in its environment: %v", gotEnv)
	}
	if agyRunEnv(gotEnv, "HTTPS_PROXY") != "http://proxy.test:3128" {
		t.Fatalf("the source's other variables must still reach agy: %v", gotEnv)
	}
	if strings.Join(inRunHome, ",") != ".gemini/antigravity-cli/antigravity-oauth-token,.git/HEAD" {
		t.Fatalf("agy's home held %v, want the token link and the repository mark only", inRunHome)
	}
	if tokenSeen != token {
		t.Fatalf("agy's home gave token %q, want the source home's", tokenSeen)
	}
	if _, err := os.Lstat(runHome); !os.IsNotExist(err) {
		t.Fatalf("agy's home %s is still there after the probe (err %v)", runHome, err)
	}
	if got := snapshotTree(t, home); got != snap {
		t.Fatalf("source home changed:\nbefore %s\nafter  %s", snap, got)
	}
	w := findWindow(t, r, "3p-weekly")
	if w.Scope != "3p" || w.Kind != KindWeekly || !approx(*w.RemainingPct, 9.068053215742111) {
		t.Fatalf("3p-weekly = %+v", w)
	}
	if DefaultTimeouts[Agy] < 60*time.Second {
		t.Fatal("agy timeout must stay generous (the CLI boots slowly)")
	}
}

// agy reads workspace configuration from each directory between its working
// directory and the root of the repository around it. The private home is in
// the temp directory, so it must be a repository root of its own: the search
// then ends there and does not reach a directory an agent can write.
func TestAgyPrivateHomeIsItsOwnRepositoryRoot(t *testing.T) {
	src := t.TempDir()
	writeFile(t, agyTokenPath(Source{Home: src}), `x`)
	home, remove, err := agyRunHome(Source{Home: src})
	if err != nil {
		t.Fatal(err)
	}
	defer remove()
	for _, dir := range []string{".git/objects", ".git/refs"} {
		if st, err := os.Stat(filepath.Join(home, dir)); err != nil || !st.IsDir() {
			t.Fatalf("%s: want a directory (err %v)", dir, err)
		}
	}
	if b, err := os.ReadFile(filepath.Join(home, ".git", "HEAD")); err != nil || !strings.HasPrefix(string(b), "ref: refs/heads/") {
		t.Fatalf(".git/HEAD = %q (err %v), want a branch reference", b, err)
	}
}

// Without a private home there is nowhere safe to run agy. The probe must
// say so and must not fall back to the source home.
func TestAgyIsNotRunWhenItsPrivateHomeCannotBeMade(t *testing.T) {
	home := t.TempDir()
	writeFile(t, agyTokenPath(Source{Home: home}), `x`)
	t.Setenv("TMPDIR", filepath.Join(t.TempDir(), "missing"))
	ran := false
	p := &Prober{
		LookPath: func(string) (string, error) { return "/bin/agy", nil },
		Exec: func(ctx context.Context, env []string, name string, args ...string) ([]byte, error) {
			ran = true
			return fixture(t, "agy_usage.json"), nil
		},
	}
	r := p.Probe(context.Background(), Source{Provider: Agy, Home: home})
	if ran || r.State != StateError || r.Cause != "scratch_home" {
		t.Fatalf("ran=%v reading=%s/%s: %s", ran, r.State, r.Cause, r.Message)
	}
}

func TestAgyLoginPromptAndTimeoutAndMissing(t *testing.T) {
	home := t.TempDir()
	writeFile(t, agyTokenPath(Source{Home: home}), `x`)
	look := func(string) (string, error) { return "/bin/agy", nil }

	p := &Prober{LookPath: look, Exec: func(ctx context.Context, env []string, name string, args ...string) ([]byte, error) {
		return fixture(t, "agy_login.txt"), errors.New("exit status 1")
	}}
	if r := p.Probe(context.Background(), Source{Provider: Agy, Home: home}); r.State != StateAuthRequired || r.Cause != "login_required" {
		t.Fatalf("login: %s/%s", r.State, r.Cause)
	}

	p = &Prober{LookPath: look, Timeouts: map[Provider]time.Duration{Agy: 30 * time.Millisecond},
		Exec: func(ctx context.Context, env []string, name string, args ...string) ([]byte, error) {
			<-ctx.Done()
			return nil, ctx.Err()
		}}
	if r := p.Probe(context.Background(), Source{Provider: Agy, Home: home}); r.State != StateError || r.Cause != "timeout" || !r.Transient() {
		t.Fatalf("timeout: %s/%s", r.State, r.Cause)
	}

	p = &Prober{LookPath: func(string) (string, error) { return "", exec.ErrNotFound }}
	if r := p.Probe(context.Background(), Source{Provider: Agy, Home: home}); r.Cause != "not_installed" {
		t.Fatalf("missing: %s", r.Cause)
	}

	// no token file: never run the CLI
	ran := false
	p = &Prober{LookPath: look, Exec: func(context.Context, []string, string, ...string) ([]byte, error) { ran = true; return nil, nil }}
	if r := p.Probe(context.Background(), Source{Provider: Agy, Home: t.TempDir()}); r.State != StateAuthRequired || ran {
		t.Fatalf("no creds: %s ran=%v", r.State, ran)
	}
}

func TestAgyNonSuccessEnvelope(t *testing.T) {
	r := parseAgyUsage([]byte(`{"status":"ERROR","response":"Please sign in to continue"}`))
	if r.State != StateAuthRequired {
		t.Fatalf("got %s", r.State)
	}
	r = parseAgyUsage([]byte(`{"status":"SUCCESS","command":{"name":"usage","data":{"groups":[{"buckets":[{"id":"x-weekly","window":"weekly"}]}]}}}`))
	if r.Cause != "schema" {
		t.Fatalf("bucket without remaining_fraction must be schema error, got %s", r.Cause)
	}
}

// ---------------------------------------------------------------- Gemini / Muse

// Message text that users see in readings and in the notes of `ccleft probe`.
const (
	geminiShutdownMessage = "quota reads for Gemini CLI personal OAuth were shut down by Google in June 2026: loadCodeAssist returns UNSUPPORTED_CLIENT and retrieveUserQuota returns PERMISSION_DENIED; no remaining-quota source exists for this login type"
	geminiAPIKeyMessage   = "no API exposes the per-project rate limits of Gemini API keys"
	museAPIKeyMessage     = "cannot read the subscription quota with a Muse API-key login; only the device-code (OAuth) login exposes it"
	museNoSubsMessage     = "the Muse Code account has no active subscription"
	musePaymentMessage    = "the Muse Code account requires a payment method"
)

func TestUnsupportedProviders(t *testing.T) {
	home := t.TempDir()
	writeFile(t, filepath.Join(home, ".gemini", "oauth_creds.json"), `{"refresh_token":"1//x"}`)
	r := Probe(context.Background(), Source{Provider: Gemini, Home: home})
	if r.State != StateUnsupported || r.Cause != "api_shutdown" || r.Message != geminiShutdownMessage || r.Account == "" {
		t.Fatalf("gemini: %+v", r)
	}
	r = Probe(context.Background(), Source{Provider: Muse, Env: map[string]string{"META_API_KEY": "mk-test"}})
	if r.State != StateUnsupported || r.Cause != "api_key_login" || r.Message != museAPIKeyMessage {
		t.Fatalf("muse: %+v", r)
	}
	r = Probe(context.Background(), Source{Provider: Muse})
	if r.State != StateAuthRequired {
		t.Fatalf("muse no key: %+v", r)
	}
}

func TestGeminiOtherLogins(t *testing.T) {
	// An API key: unsupported, and the account follows the key, not the home.
	r := Probe(context.Background(), Source{Provider: Gemini, Env: map[string]string{"GEMINI_API_KEY": "gk-test"}})
	if r.State != StateUnsupported || r.Cause != "api_key_login" || r.Message != geminiAPIKeyMessage || r.Account == "" {
		t.Fatalf("gemini api key: %+v", r)
	}
	other := Probe(context.Background(), Source{Provider: Gemini, Env: map[string]string{"GOOGLE_API_KEY": "gk-other"}})
	if other.Account == "" || other.Account == r.Account {
		t.Fatalf("different keys must have different accounts: %q vs %q", r.Account, other.Account)
	}
	// No login at all is a credential problem, not a shutdown.
	r = Probe(context.Background(), Source{Provider: Gemini, Home: t.TempDir()})
	if r.State != StateAuthRequired || r.Cause != "no_credentials" || !errors.Is(r.Err(), ErrNoCredentials) {
		t.Fatalf("gemini no login: %+v", r)
	}
}

func TestGeminiCLIHomeOverride(t *testing.T) {
	// GEMINI_CLI_HOME replaces Home as the root of .gemini/oauth_creds.json.
	cliHome := t.TempDir()
	writeFile(t, filepath.Join(cliHome, ".gemini", "oauth_creds.json"), `{"refresh_token":"1//cli"}`)
	r := Probe(context.Background(), Source{Provider: Gemini, Home: t.TempDir(), Env: map[string]string{"GEMINI_CLI_HOME": cliHome}})
	if r.State != StateUnsupported || r.Cause != "api_shutdown" {
		t.Fatalf("override not used: %+v", r)
	}
	// The account follows the refresh token, so two homes with one login agree.
	home := t.TempDir()
	writeFile(t, filepath.Join(home, ".gemini", "oauth_creds.json"), `{"refresh_token":"1//cli"}`)
	same := Probe(context.Background(), Source{Provider: Gemini, Home: home})
	if same.Account == "" || same.Account != r.Account {
		t.Fatalf("same refresh token must give the same account: %q vs %q", same.Account, r.Account)
	}
}

func TestAgyAvailable(t *testing.T) {
	dir := t.TempDir()
	bin := filepath.Join(dir, "agy-test")
	writeFile(t, bin, "#!/bin/sh\nexit 0\n")
	if err := os.Chmod(bin, 0o755); err != nil {
		t.Fatal(err)
	}
	if !AgyAvailable(bin) {
		t.Fatal("an executable path must be available")
	}
	if AgyAvailable(filepath.Join(dir, "missing")) {
		t.Fatal("a missing path must not be available")
	}
	t.Setenv("PATH", dir)
	if AgyAvailable("") {
		t.Fatal("empty path looks up \"agy\" on PATH, which is not there")
	}
}

// ---------------------------------------------------------------- Kiro

func TestKiroUsage(t *testing.T) {
	u := newUpstream(t, serveJSON(200, fixture(t, "kiro_usage.json")))
	r := testProber(Kiro, u, nil).Probe(context.Background(), Source{Provider: Kiro, Env: map[string]string{"KIRO_API_KEY": " ksk_TESTKEY \n"}})
	if r.State != StateOK || r.Plan != "KIRO POWER" {
		t.Fatalf("got %s %q %s", r.State, r.Plan, r.Message)
	}
	req, body := u.last()
	if req.Method != "POST" || req.Header.Get("X-Amz-Target") != "AmazonCodeWhispererService.GetUsageLimits" ||
		req.Header.Get("tokentype") != "API_KEY" || req.Header.Get("Content-Type") != "application/x-amz-json-1.0" ||
		req.Header.Get("Authorization") != "Bearer ksk_TESTKEY" {
		t.Fatalf("headers %v", req.Header)
	}
	if !bytes.Contains(body, []byte(`"resourceType":"AGENTIC_REQUEST"`)) || !bytes.Contains(body, []byte(`"origin":"AI_EDITOR"`)) {
		t.Fatalf("body %s", body)
	}
	w := findWindow(t, r, "plan")
	if w.Kind != KindMonthly || !approx(*w.Used, 289.22) || !approx(*w.Limit, 10000) || w.ResetsAt.Unix() != 1790812800 || w.Unit != UnitCredits {
		t.Fatalf("plan = %+v", w)
	}
	for _, w := range r.Windows {
		if w.ID == "overage" {
			t.Fatal("overage window must not appear when overage is DISABLED")
		}
	}
}

func TestKiroBonusAndOverage(t *testing.T) {
	u := newUpstream(t, serveJSON(200, fixture(t, "kiro_usage_bonus_overage.json")))
	r := testProber(Kiro, u, nil).Probe(context.Background(), Source{Provider: Kiro, Credentials: "ksk_x"})
	plan := findWindow(t, r, "plan")
	// plan usage = currentUsage − currentOverages = 1000 → depleted
	if !approx(*plan.Used, 1000) || !plan.Depleted() {
		t.Fatalf("plan = %+v", plan)
	}
	bonus := findWindow(t, r, "bonus:welcome500")
	if bonus.Binding || !bonus.Depleted() || bonus.ResetsAt.Unix() != 1791417600 {
		t.Fatalf("bonus = %+v", bonus)
	}
	ov := findWindow(t, r, "overage")
	if !approx(*ov.Used, 120.5) || !approx(*ov.Limit, 500) {
		t.Fatalf("overage = %+v", ov)
	}
	// plan + bonus used, but enabled overage still has 379.5 credits
	if r.State != StateOK {
		t.Fatalf("state = %s", r.State)
	}
	for _, w := range r.Windows {
		if w.ID == "bonus:old" {
			t.Fatal("expired bonus must be skipped")
		}
	}
}

func TestKiroSkipsBonusWithoutUsage(t *testing.T) {
	var kr kiroResp
	if err := json.Unmarshal([]byte(`{
		"usageBreakdownList": [{
			"currentUsage": 10,
			"usageLimit": 100,
			"freeTrialInfo": {"freeTrialStatus": "ACTIVE"},
			"bonuses": [{"bonusCode": "welcome", "status": "ACTIVE"}]
		}]
	}`), &kr); err != nil {
		t.Fatal(err)
	}

	r := parseKiroUsage(kr)
	if r.State != StateOK || len(r.Windows) != 1 || r.Windows[0].ID != "plan" {
		t.Fatalf("got state %s and windows %+v, want only the plan window", r.State, r.Windows)
	}

	r = parseKiroUsage(kiroResp{UsageBreakdownList: []kiroCredit{{}}})
	if r.State != StateError || r.Cause != "schema" {
		t.Fatalf("missing plan usage got %s/%s, want schema error", r.State, r.Cause)
	}
}

// assertUniqueWindows checks that r carries exactly the windows in want and
// that they render to distinct Prometheus series.
func assertUniqueWindows(t *testing.T, r Reading, want ...string) {
	t.Helper()
	var got []string
	for _, w := range r.Windows {
		got = append(got, w.ID)
	}
	if !slices.Equal(got, want) {
		t.Errorf("window IDs = %q, want %q", got, want)
	}
	var out bytes.Buffer
	if err := WritePrometheus(&out, []Reading{r}); err != nil {
		t.Fatal(err)
	}
	seen := map[string]bool{}
	for _, line := range strings.Split(strings.TrimSpace(out.String()), "\n") {
		series := line[:strings.LastIndex(line, " ")]
		if !strings.HasPrefix(line, "#") && seen[series] {
			t.Errorf("repeated series %s", series)
		}
		seen[series] = true
	}
}

func TestWindowIDsAreUnique(t *testing.T) {
	for _, tc := range []struct {
		name, payload string
		want          []string
	}{
		{"kiro same bonus in two breakdowns", `{"usageBreakdownList": [
			{"resourceType": "CREDIT", "currentUsage": 1, "usageLimit": 100,
			 "bonuses": [{"bonusCode": "WELCOME", "status": "ACTIVE", "currentUsage": 2, "usageLimit": 100}]},
			{"resourceType": "AGENTIC_REQUEST", "currentUsage": 1, "usageLimit": 100,
			 "bonuses": [{"bonusCode": "WELCOME", "status": "ACTIVE", "currentUsage": 40, "usageLimit": 100}]}
		]}`, []string{"plan:credit", "bonus:welcome:credit", "plan:agentic_request", "bonus:welcome:agentic_request"}},
		{"kiro two unnamed bonuses", `{"usageBreakdownList": [{"currentUsage": 1, "usageLimit": 100, "bonuses": [
			{"currentUsage": 2, "usageLimit": 100},
			{"currentUsage": 40, "usageLimit": 100}
		]}]}`, []string{"plan", "bonus:unnamed", "bonus:unnamed:2"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var kr kiroResp
			if err := json.Unmarshal([]byte(tc.payload), &kr); err != nil {
				t.Fatal(err)
			}
			assertUniqueWindows(t, parseKiroUsage(kr), tc.want...)
		})
	}

	t.Run("codex shared metered_feature", func(t *testing.T) {
		var u codexUsage
		if err := json.Unmarshal([]byte(`{"additional_rate_limits": [
			{"limit_name": "A", "metered_feature": "codex_x", "rate_limit": {"primary_window": {"used_percent": 20}}},
			{"limit_name": "B", "metered_feature": "codex_x", "rate_limit": {"primary_window": {"used_percent": 90}}},
			{"limit_name": "B", "metered_feature": "codex_x", "rate_limit": {"primary_window": {"used_percent": 50}}}
		]}`), &u); err != nil {
			t.Fatal(err)
		}
		assertUniqueWindows(t, parseCodexUsage(u, time.Now()),
			"codex_x:five_hour", "codex_x:b:five_hour", "codex_x:b:2:five_hour")
	})
}

func TestKiroLimitedAndAuth(t *testing.T) {
	kr := kiroResp{UsageBreakdownList: []kiroCredit{{UsageLimit: flexNum{1000, true}, CurrentUsage: flexNum{1000, true}}}}
	if r := parseKiroUsage(kr); r.State != StateLimited {
		t.Fatalf("got %s", r.State)
	}
	u := newUpstream(t, serveJSON(400, fixture(t, "kiro_access_denied.json")))
	r := testProber(Kiro, u, nil).Probe(context.Background(), Source{Provider: Kiro, Credentials: "ksk_bad"})
	if r.State != StateAuthRequired || !strings.Contains(r.Message, "AccessDeniedException") {
		t.Fatalf("got %s %s", r.State, r.Message)
	}
	checkKiroErr(t, r, StateAuthRequired, false)
	if r := Probe(context.Background(), Source{Provider: Kiro}); r.Cause != "no_credentials" {
		t.Fatalf("no key: %s", r.Cause)
	}
}

func checkKiroErr(t *testing.T, r Reading, st State, transient bool) {
	t.Helper()
	var pe *ProbeError
	if !errors.As(r.Err(), &pe) {
		t.Fatalf("Err() = %v, want *ProbeError", r.Err())
	}
	if pe.State != r.State || pe.Cause != r.Cause || pe.State != st {
		t.Fatalf("ProbeError %s/%s, reading %s/%s, want state %s", pe.State, pe.Cause, r.State, r.Cause, st)
	}
	if r.Transient() != transient {
		t.Fatalf("Transient() = %v, want %v", r.Transient(), transient)
	}
}

func TestKiroThrottling(t *testing.T) {
	u := newUpstream(t, serveJSON(400, []byte(`{"__type":"com.amazon.coral.availability#ThrottlingException","message":"slow down"}`)))
	r := testProber(Kiro, u, nil).Probe(context.Background(), Source{Provider: Kiro, Credentials: "ksk_x"})
	if r.State != StateRateLimited || r.Cause != "throttled" {
		t.Fatalf("got %s/%s", r.State, r.Cause)
	}
	checkKiroErr(t, r, StateRateLimited, true)
}

// ---------------------------------------------------------------- Copilot

func TestCopilotLimitedWhenRemainingZero(t *testing.T) {
	u := newUpstream(t, serveJSON(200, fixture(t, "copilot_user.json")))
	r := testProber(Copilot, u, nil).Probe(context.Background(), Source{Provider: Copilot, Env: map[string]string{"GH_TOKEN": "gho_TEST"}})
	if r.State != StateLimited {
		t.Fatalf("state = %s, want limited", r.State)
	}
	req, _ := u.last()
	if req.URL.Path != "/copilot_internal/user" || req.Header.Get("Authorization") != "token gho_TEST" {
		t.Fatalf("request %s %v", req.URL.Path, req.Header)
	}
	w := findWindow(t, r, "premium_interactions")
	if w.Kind != KindMonthly || *w.Limit != 300 || *w.Remaining != 0 || w.ResetsAt.Format("2006-01-02") != "2026-10-01" {
		t.Fatalf("premium = %+v", w)
	}
	if len(r.Windows) != 1 || !strings.Contains(r.Message, "chat: unlimited") || r.Plan != "individual_pro" {
		t.Fatalf("unlimited quotas should be notes, not windows: %+v %q", r.Windows, r.Message)
	}
}

func TestCopilotFreeTierAndTokenFiles(t *testing.T) {
	u := newUpstream(t, serveJSON(200, fixture(t, "copilot_user_free.json")))
	home := t.TempDir()
	writeFile(t, filepath.Join(home, ".config", "gh", "hosts.yml"), "github.com:\n    oauth_token: gho_FROMHOSTS\n    user: example\n    git_protocol: https\n")
	r := testProber(Copilot, u, nil).Probe(context.Background(), Source{Provider: Copilot, Home: home})
	if r.State != StateOK {
		t.Fatalf("state %s %s", r.State, r.Message)
	}
	if req, _ := u.last(); req.Header.Get("Authorization") != "token gho_FROMHOSTS" {
		t.Fatal("hosts.yml token not used")
	}
	w := findWindow(t, r, "completions")
	if *w.Used != 267 || *w.Limit != 2000 || w.ResetsAt.Format("2006-01-02") != "2026-10-12" {
		t.Fatalf("completions = %+v", w)
	}

	// Copilot editor token takes precedence over gh.
	writeFile(t, filepath.Join(home, ".config", "github-copilot", "apps.json"), `{"github.com:Iv1.test":{"user":"x","oauth_token":"ghu_FROMAPPS"}}`)
	_ = testProber(Copilot, u, nil).Probe(context.Background(), Source{Provider: Copilot, Home: home})
	if req, _ := u.last(); req.Header.Get("Authorization") != "token ghu_FROMAPPS" {
		t.Fatal("apps.json token not preferred")
	}
}

func TestCopilotGHConfigDirWithoutHome(t *testing.T) {
	u := newUpstream(t, serveJSON(200, fixture(t, "copilot_user_free.json")))
	dir := t.TempDir()
	writeFile(t, filepath.Join(dir, "hosts.yml"), "github.com:\n    oauth_token: gho_FROMGHDIR\n")
	r := testProber(Copilot, u, nil).Probe(context.Background(), Source{Provider: Copilot, Env: map[string]string{"GH_CONFIG_DIR": dir}})
	if r.State != StateOK {
		t.Fatalf("state %s %s", r.State, r.Message)
	}
	if req, _ := u.last(); req.Header.Get("Authorization") != "token gho_FROMGHDIR" {
		t.Fatal("GH_CONFIG_DIR hosts.yml token not used")
	}
}

func TestCopilotNoEntitlement(t *testing.T) {
	u := newUpstream(t, serveJSON(404, []byte(`{"message":"Not Found"}`)))
	r := testProber(Copilot, u, nil).Probe(context.Background(), Source{Provider: Copilot, Credentials: "gho_x"})
	if r.State != StateUnsupported || r.Cause != "no_copilot" {
		t.Fatalf("got %s/%s", r.State, r.Cause)
	}
	if r.Transient() || r.RetryAt != nil {
		t.Fatalf("unsupported must not be transient: transient=%v retryAt=%v", r.Transient(), r.RetryAt)
	}
	var pe *ProbeError
	if !errors.As(r.Err(), &pe) || pe.State != StateUnsupported || pe.Cause != "no_copilot" {
		t.Fatalf("err = %v", r.Err())
	}
}

// ---------------------------------------------------------------- DeepSeek

func TestDeepSeek(t *testing.T) {
	u := newUpstream(t, serveJSON(200, fixture(t, "deepseek_balance.json")))
	r := testProber(DeepSeek, u, nil).Probe(context.Background(), Source{Provider: DeepSeek, Env: map[string]string{"DEEPSEEK_API_KEY": "sk-test"}})
	if r.State != StateOK || !approx(*findWindow(t, r, "balance:usd").Remaining, 12.47) {
		t.Fatalf("got %+v", r)
	}
	u2 := newUpstream(t, serveJSON(200, fixture(t, "deepseek_balance_empty.json")))
	r = testProber(DeepSeek, u2, nil).Probe(context.Background(), Source{Provider: DeepSeek, Credentials: "sk-test"})
	if r.State != StateExhausted {
		t.Fatalf("empty balance: %s", r.State)
	}
}

// ---------------------------------------------------------------- Muse

func TestMuseUsage(t *testing.T) {
	u := newUpstream(t, serveJSON(200, fixture(t, "muse_key.json")))
	home := t.TempDir()
	writeFile(t, filepath.Join(home, ".config", "muse", "auth.json"), fixture(t, "muse_auth.json"))

	r := testProber(Muse, u, nil).Probe(context.Background(), Source{Provider: Muse, Home: home})
	if r.State != StateOK {
		t.Fatalf("state = %s (%s: %s)", r.State, r.Cause, r.Message)
	}
	req, body := u.last()
	if req.Method != http.MethodPost || req.URL.Path != "/muse-code/key" ||
		req.Header.Get("Authorization") != "Bearer dca:synthetic-device-token" ||
		req.Header.Get("x-api-version") != "1.0.0" ||
		string(body) != "{}" {
		t.Fatalf("bad request: %s %s headers=%v body=%q", req.Method, req.URL.Path, req.Header, string(body))
	}
	if r.Plan != "Muse Code Power Usage" || len(r.Account) != 16 {
		t.Fatalf("plan/account = %q/%q", r.Plan, r.Account)
	}
	fh := findWindow(t, r, "five_hour")
	if fh.Kind != KindFiveHour || !fh.Binding || !approx(*fh.UsedPct, 24) || !approx(*fh.RemainingPct, 76) ||
		fh.ResetsAt == nil || fh.ResetsAt.Format(time.RFC3339) != "2026-09-24T22:00:00Z" {
		t.Fatalf("five_hour = %+v", fh)
	}
	wk := findWindow(t, r, "weekly")
	if wk.Kind != KindWeekly || !wk.Binding || !approx(*wk.UsedPct, 40) || !approx(*wk.RemainingPct, 60) ||
		wk.ResetsAt == nil || wk.ResetsAt.Format(time.RFC3339) != "2026-09-27T19:00:00Z" {
		t.Fatalf("weekly = %+v", wk)
	}
	// Inference key and payment card metadata from /muse-code/key must never surface.
	for _, secret := range []string{"LLM|", "Visa-0000", "synthetic-device-token", "muse-user"} {
		if strings.Contains(r.Message, secret) || strings.Contains(r.Plan, secret) || strings.Contains(r.Account, secret) {
			t.Fatalf("reading leaked %q: %+v", secret, r)
		}
	}
}

func TestMuseLimitedAndEdgeResponses(t *testing.T) {
	t.Run("limited when window hits 100%", func(t *testing.T) {
		body := `{"is_subs_active":true,"subs_tier_name":"Muse Code High Usage","subs_usage":{"window":{"used_percent":100,"window_duration_mins":300,"resets_at":1790287200},"weekly":{"used_percent":15,"resets_at":1790535600}}}`
		u := newUpstream(t, serveJSON(200, []byte(body)))
		r := testProber(Muse, u, nil).Probe(context.Background(), Source{Provider: Muse, Credentials: "dca:synthetic"})
		if r.State != StateLimited || r.Plan != "Muse Code High Usage" {
			t.Fatalf("got %+v", r)
		}
	})

	t.Run("idle null subs_usage is transient measurement gap", func(t *testing.T) {
		u := newUpstream(t, serveJSON(200, fixture(t, "muse_key_idle.json")))
		r := testProber(Muse, u, nil).Probe(context.Background(), Source{Provider: Muse, Credentials: "dca:synthetic"})
		if r.State != StateError || r.Cause != "no_usage_windows" || !r.Transient() || r.Plan != "Muse Code Everyday Usage" {
			t.Fatalf("idle response = %+v", r)
		}
	})

	t.Run("no subscription and payment required are unsupported", func(t *testing.T) {
		u := newUpstream(t, serveJSON(200, fixture(t, "muse_key_no_subs.json")))
		r := testProber(Muse, u, nil).Probe(context.Background(), Source{Provider: Muse, Credentials: "dca:synthetic"})
		if r.State != StateUnsupported || r.Cause != "no_subscription" || r.Message != museNoSubsMessage || r.Transient() {
			t.Fatalf("no_subs = %+v", r)
		}

		u2 := newUpstream(t, serveJSON(200, []byte(`{"require_payment":true,"is_subs_active":false}`)))
		r = testProber(Muse, u2, nil).Probe(context.Background(), Source{Provider: Muse, Credentials: "dca:synthetic"})
		if r.State != StateUnsupported || r.Cause != "payment_required" || r.Message != musePaymentMessage || r.Transient() {
			t.Fatalf("payment_required = %+v", r)
		}
	})

	t.Run("unrecognized schema", func(t *testing.T) {
		for _, body := range []string{`{}`, `{"is_subs_active":true,"subs_usage":{}}`} {
			u := newUpstream(t, serveJSON(200, []byte(body)))
			r := testProber(Muse, u, nil).Probe(context.Background(), Source{Provider: Muse, Credentials: "dca:synthetic"})
			if r.State != StateError || r.Cause != "schema" {
				t.Fatalf("body %s -> %+v", body, r)
			}
		}
	})

	t.Run("http 401 and 429 and secret redaction", func(t *testing.T) {
		u401 := newUpstream(t, serveJSON(401, []byte(`{"error":"bad dca:SECRET_TOKEN and LLM|SECRET_KEY"}`)))
		r := testProber(Muse, u401, nil).Probe(context.Background(), Source{Provider: Muse, Credentials: "dca:synthetic"})
		if r.State != StateAuthRequired || r.Cause != "http_401" || !strings.Contains(r.Message, "muse login") {
			t.Fatalf("401 = %+v", r)
		}
		if strings.Contains(r.Message, "SECRET_TOKEN") || strings.Contains(r.Message, "SECRET_KEY") {
			t.Fatalf("secret leaked in message: %q", r.Message)
		}

		u429 := newUpstream(t, func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Retry-After", "45")
			w.WriteHeader(429)
			_, _ = w.Write([]byte(`{"error":"rate limited"}`))
		})
		r = testProber(Muse, u429, nil).Probe(context.Background(), Source{Provider: Muse, Credentials: "dca:synthetic"})
		if r.State != StateRateLimited || r.Cause != "http_429" || r.RetryAt == nil || !r.Transient() {
			t.Fatalf("429 = %+v", r)
		}
	})
}

func TestMuseIdentifyPathsAndStates(t *testing.T) {
	u := newUpstream(t, serveJSON(200, fixture(t, "muse_key.json")))
	p := testProber(Muse, u, nil)

	// DetectHome and XDG_CONFIG_HOME / MUSE_CONFIG_DIR / MUSE_AUTH_PATH overrides.
	home := t.TempDir()
	writeFile(t, filepath.Join(home, ".config", "muse", "auth.json"), fixture(t, "muse_auth.json"))
	if got := DetectHome(home, nil); len(got) != 1 || got[0].Provider != Muse {
		t.Fatalf("DetectHome = %+v, want [muse]", got)
	}

	xdg := t.TempDir()
	writeFile(t, filepath.Join(xdg, "muse", "auth.json"), fixture(t, "muse_auth.json"))
	if got := DetectHome(t.TempDir(), map[string]string{"XDG_CONFIG_HOME": xdg}); len(got) != 1 || got[0].Provider != Muse {
		t.Fatalf("DetectHome XDG = %+v", got)
	}
	if r := p.Probe(context.Background(), Source{Provider: Muse, Home: t.TempDir(), Env: map[string]string{"XDG_CONFIG_HOME": xdg}}); r.State != StateOK {
		t.Fatalf("XDG probe = %+v", r)
	}

	cfgDir := t.TempDir()
	writeFile(t, filepath.Join(cfgDir, "auth.json"), fixture(t, "muse_auth.json"))
	if r := p.Probe(context.Background(), Source{Provider: Muse, Home: t.TempDir(), Env: map[string]string{"MUSE_CONFIG_DIR": cfgDir}}); r.State != StateOK {
		t.Fatalf("MUSE_CONFIG_DIR probe = %+v", r)
	}

	authFile := filepath.Join(t.TempDir(), "custom.json")
	writeFile(t, authFile, fixture(t, "muse_auth.json"))
	if r := p.Probe(context.Background(), Source{Provider: Muse, Home: t.TempDir(), Env: map[string]string{"MUSE_AUTH_PATH": authFile}}); r.State != StateOK {
		t.Fatalf("MUSE_AUTH_PATH probe = %+v", r)
	}

	// Homes sharing the same user_email produce the same account fingerprint even with different tokens.
	otherHome := t.TempDir()
	writeFile(t, filepath.Join(otherHome, ".config", "muse", "auth.json"), map[string]any{
		"schema_version": 1,
		"providers": map[string]any{
			"meta": map[string]any{
				"mechanism":    "oauth",
				"access_token": "dca:other-token",
				"user_email":   "MUSE-USER@EXAMPLE.INVALID",
			},
		},
	})
	acct1, _ := p.Identify(Source{Provider: Muse, Home: home})
	acct2, _ := p.Identify(Source{Provider: Muse, Home: otherHome})
	if acct1 == "" || acct1 != acct2 {
		t.Fatalf("email fingerprint mismatch: %q vs %q", acct1, acct2)
	}

	// Keychain-only metadata (no inline token) reports no_credentials without hitting upstream.
	beforeCalls := u.calls.Load()
	kcHome := t.TempDir()
	writeFile(t, filepath.Join(kcHome, ".config", "muse", "auth.json"), `{"schema_version":1,"providers":{"meta":{"mechanism":"oauth","storage":"keychain"}}}`)
	if r := p.Probe(context.Background(), Source{Provider: Muse, Home: kcHome}); r.State != StateAuthRequired || r.Cause != "no_credentials" || !strings.Contains(r.Message, "keychain") {
		t.Fatalf("keychain-only = %+v", r)
	}

	// Expired token with refresh token -> transient token_expired; without -> login_expired.
	expHome := t.TempDir()
	writeFile(t, filepath.Join(expHome, ".config", "muse", "auth.json"), map[string]any{
		"schema_version": 1,
		"providers": map[string]any{
			"meta": map[string]any{
				"mechanism":     "oauth",
				"access_token":  "dca:expired",
				"refresh_token": "ref",
				"expires_at":    testNow.Add(-time.Minute).Unix(),
			},
		},
	})
	if r := p.Probe(context.Background(), Source{Provider: Muse, Home: expHome}); r.State != StateAuthRequired || r.Cause != "token_expired" || !r.Transient() {
		t.Fatalf("token_expired = %+v", r)
	}

	expNoRefHome := t.TempDir()
	writeFile(t, filepath.Join(expNoRefHome, ".config", "muse", "auth.json"), map[string]any{
		"schema_version": 1,
		"providers": map[string]any{
			"meta": map[string]any{
				"mechanism":    "oauth",
				"access_token": "dca:expired",
				"expires_at":   testNow.Unix(),
			},
		},
	})
	if r := p.Probe(context.Background(), Source{Provider: Muse, Home: expNoRefHome}); r.State != StateAuthRequired || r.Cause != "login_expired" || r.Transient() {
		t.Fatalf("login_expired = %+v", r)
	}

	// API-key logins (auth.json api_key, Source.Credentials without dca:, oauth LLM| token).
	apiHome := t.TempDir()
	writeFile(t, filepath.Join(apiHome, ".config", "muse", "auth.json"), `{"schema_version":1,"providers":{"meta":{"api_key":"LLM_stored_key"}}}`)
	if r := p.Probe(context.Background(), Source{Provider: Muse, Home: apiHome}); r.State != StateUnsupported || r.Cause != "api_key_login" || r.Message != museAPIKeyMessage {
		t.Fatalf("stored api_key = %+v", r)
	}
	if r := p.Probe(context.Background(), Source{Provider: Muse, Credentials: "LLM_override"}); r.State != StateUnsupported || r.Cause != "api_key_login" || r.Message != museAPIKeyMessage {
		t.Fatalf("credentials api_key = %+v", r)
	}
	wrongKindHome := t.TempDir()
	writeFile(t, filepath.Join(wrongKindHome, ".config", "muse", "auth.json"), `{"schema_version":1,"providers":{"meta":{"mechanism":"oauth","access_token":"LLM|wrong"}}}`)
	if r := p.Probe(context.Background(), Source{Provider: Muse, Home: wrongKindHome}); r.State != StateUnsupported || r.Cause != "api_key_login" || r.Message != museAPIKeyMessage {
		t.Fatalf("oauth LLM| = %+v", r)
	}
	if u.calls.Load() != beforeCalls {
		t.Fatalf("local identify failures hit upstream %d times", u.calls.Load()-beforeCalls)
	}

	// Unsupported schema_version, malformed JSON, and non-dca oauth token.
	badVer := t.TempDir()
	writeFile(t, filepath.Join(badVer, ".config", "muse", "auth.json"), `{"schema_version":99}`)
	if r := p.Probe(context.Background(), Source{Provider: Muse, Home: badVer}); r.State != StateAuthRequired || r.Cause != "no_credentials" {
		t.Fatalf("bad schema_version = %+v", r)
	}
	malformed := t.TempDir()
	writeFile(t, filepath.Join(malformed, ".config", "muse", "auth.json"), `{`)
	if r := p.Probe(context.Background(), Source{Provider: Muse, Home: malformed}); r.State != StateAuthRequired || r.Cause != "no_credentials" {
		t.Fatalf("malformed json = %+v", r)
	}
	badPrefix := t.TempDir()
	writeFile(t, filepath.Join(badPrefix, ".config", "muse", "auth.json"), `{"schema_version":1,"providers":{"meta":{"mechanism":"oauth","access_token":"opaque-token"}}}`)
	if r := p.Probe(context.Background(), Source{Provider: Muse, Home: badPrefix}); r.State != StateAuthRequired || r.Cause != "invalid_credentials" {
		t.Fatalf("non-dca token = %+v", r)
	}
}

func TestMuseClientStaleOnIdleNullSubsUsage(t *testing.T) {
	clk := &clock{t: testNow}
	var call int
	u := newUpstream(t, func(w http.ResponseWriter, r *http.Request) {
		call++
		w.Header().Set("Content-Type", "application/json")
		if call == 1 {
			_, _ = w.Write(fixture(t, "muse_key.json"))
			return
		}
		_, _ = w.Write(fixture(t, "muse_key_idle.json"))
	})
	p := testProber(Muse, u, clk)
	c := NewClient(p)
	home := t.TempDir()
	writeFile(t, filepath.Join(home, ".config", "muse", "auth.json"), fixture(t, "muse_auth.json"))

	r1 := c.Get(context.Background(), Source{Provider: Muse, Home: home})
	if r1.State != StateOK || r1.Stale || len(r1.Windows) != 2 {
		t.Fatalf("first reading = %+v", r1)
	}
	clk.Advance(2 * time.Minute)
	r2 := c.Get(context.Background(), Source{Provider: Muse, Home: home})
	if !r2.Stale || r2.State != StateOK || r2.Cause != "no_usage_windows" || len(r2.Windows) != 2 {
		t.Fatalf("idle after good reading should serve stale last-good: %+v", r2)
	}
}

func TestOpenCodeUnmetered(t *testing.T) {
	home := t.TempDir()
	if got := DetectHome(home, nil); len(got) != 0 {
		t.Fatalf("empty home detected: %+v", got)
	}
	r := Probe(context.Background(), Source{Provider: OpenCode, Home: home})
	if r.State != StateAuthRequired || r.Cause != "no_credentials" {
		t.Fatalf("opencode empty: %+v", r)
	}
	writeFile(t, filepath.Join(home, ".local", "share", "opencode", "auth.json"), `{"x":{"type":"api","key":"sk-secret"}}`)
	got := DetectHome(home, nil)
	if len(got) != 1 || got[0].Provider != OpenCode {
		t.Fatalf("detect: %+v", got)
	}
	r = Probe(context.Background(), got[0])
	if r.State != StateUnsupported || r.Cause != "unmetered" || r.Account == "" || strings.Contains(r.Message, "sk-secret") {
		t.Fatalf("opencode: %+v", r)
	}
}

func TestOpenCodeSingleXDGHomeRoot(t *testing.T) {
	cwd := t.TempDir()
	writeFile(t, filepath.Join(cwd, "opencode", "auth.json"), `{"x":{"type":"api","key":"sk-secret"}}`)
	writeFile(t, filepath.Join(cwd, "opencode", "opencode.json"), `{}`)
	t.Chdir(cwd)

	for _, tc := range []struct {
		name  string
		env   map[string]string
		paths int
	}{
		{name: "data only", env: map[string]string{"XDG_DATA_HOME": t.TempDir()}, paths: 1},
		{name: "config only", env: map[string]string{"XDG_CONFIG_HOME": t.TempDir()}, paths: 2},
	} {
		t.Run(tc.name, func(t *testing.T) {
			src := Source{Provider: OpenCode, Env: tc.env}
			paths := opencodePaths(src)
			if len(paths) != tc.paths {
				t.Fatalf("opencodePaths = %q, want %d paths", paths, tc.paths)
			}
			for _, p := range paths {
				if !filepath.IsAbs(p) {
					t.Errorf("opencodePaths returned working-directory-relative path %q", p)
				}
			}
			if got := DetectHome("", tc.env); len(got) != 0 {
				t.Fatalf("DetectHome with empty home and %s detected: %+v", tc.name, got)
			}
			r := Probe(context.Background(), src)
			if r.State != StateAuthRequired || r.Cause != "no_credentials" {
				t.Fatalf("Probe with empty home and %s: %+v", tc.name, r)
			}
		})
	}
}
