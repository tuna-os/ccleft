package ccleft

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
)

// Agy (Google Antigravity CLI): there is no HTTP quota endpoint we can call
// with its token, so ccleft runs
//
//	agy --print /usage --output-format json
//
// with a minimal explicit environment and a 90 s deadline (the CLI boots
// slowly; Hive's 10 s deadline timed out routinely). The envelope's
// command.data carries groups[].buckets[] with remaining_fraction and
// reset_time. The request consumes no model turn (num_turns 0, total_tokens 0).
//
// HOME is neither the ccleft process's home nor the source home. agy takes
// more from its home than the login: it starts every MCP server listed in
// .gemini/config/mcp_config.json as soon as it boots, before any login, and
// reads hooks, plugins and settings from there too. The source home is written
// by the agent, so agy run in it would run that agent's commands as ccleft,
// which can read every other home. agy therefore runs in a home made for the
// one run (see agyRunHome) that holds a link to the source's token file and
// nothing else.

func init() {
	register(Agy, impl{identify: agyIdentify, fetch: agyFetch, cred: credentialSpec{
		order:  3,
		detect: func(src Source) bool { return fileExists(agyTokenPath(src)) },
	}})
}

func agyTokenPath(src Source) string {
	return src.path(".gemini", "antigravity-cli", "antigravity-oauth-token")
}

func agyIdentify(p *Prober, src Source) (credential, *Reading) {
	if src.Home == "" {
		r := fail(Agy, StateAuthRequired, "no_credentials", fmt.Errorf("%w: agy needs a home directory", ErrNoCredentials))
		return credential{}, &r
	}
	tok := agyTokenPath(src)
	if !fileExists(tok) {
		r := fail(Agy, StateAuthRequired, "no_credentials", fmt.Errorf("%w: %s missing (run agy and log in)", ErrNoCredentials, tok))
		return credential{}, &r
	}
	c := credential{account: agyAccount(tok, src.Home)}
	// agy reads the token file itself, so the file's content is what tells
	// two homes of one Google account apart.
	if b, err := readFile(tok); err == nil {
		c.token = string(b)
	}
	return c, nil
}

// agyAccount fingerprints the Google account behind an agy token file, so
// agent homes that share one login (typically via a symlinked ~/.gemini)
// collapse to ONE reading and ONE CLI run. agy 1.2.x writes
//
//	{"auth_method": "consumer", "id_token": "<JWT>",
//	 "token": {"access_token", "expiry", "refresh_token", "token_type"}}
//
// Identity, most stable first: the id_token's `sub` (the Google account id,
// unchanged across refreshes), its `email`, then the refresh token (nested
// under "token" or, in older files, top-level). Only when none is readable
// does the home path stand in — which cannot dedupe across homes.
func agyAccount(tokPath, home string) string {
	var t map[string]any
	if readJSON(tokPath, &t) == nil {
		str := func(m map[string]any, k string) string {
			if m == nil {
				return ""
			}
			s, _ := m[k].(string)
			return strings.TrimSpace(s)
		}
		if claims := jwtClaims(str(t, "id_token")); claims != nil {
			if sub, _ := claims["sub"].(string); sub != "" {
				return fingerprint(Agy, "sub:"+sub)
			}
			if email, _ := claims["email"].(string); email != "" {
				return fingerprint(Agy, "email:"+strings.ToLower(email))
			}
		}
		nested, _ := t["token"].(map[string]any)
		for _, m := range []map[string]any{nested, t} {
			for _, k := range []string{"refresh_token", "refreshToken"} {
				if s := str(m, k); s != "" {
					return fingerprint(Agy, "refresh_token:"+s)
				}
			}
		}
		for _, k := range []string{"email", "account"} {
			if s := str(t, k); s != "" {
				return fingerprint(Agy, k+":"+s)
			}
		}
	}
	return fingerprint(Agy, "home:"+filepath.Clean(home))
}

// agyRunHome makes the home agy runs in and returns it with the function that
// removes it. The directory is new, readable by ccleft only, and holds one
// entry: a link at the token path that points to the source's token file. The
// token is linked, not copied, so ccleft never holds a second copy of a
// credential, and a source home mounted read-only stays unwritten.
func agyRunHome(src Source) (string, func(), error) {
	tok, err := filepath.Abs(agyTokenPath(src))
	if err != nil {
		return "", nil, err
	}
	dir, err := os.MkdirTemp("", "ccleft-agy-")
	if err != nil {
		return "", nil, err
	}
	remove := func() { _ = os.RemoveAll(dir) }
	link := agyTokenPath(Source{Home: dir})
	if err := os.MkdirAll(filepath.Dir(link), 0o700); err != nil {
		remove()
		return "", nil, err
	}
	if err := os.Symlink(tok, link); err != nil {
		remove()
		return "", nil, err
	}
	if err := agyMarkRoot(dir); err != nil {
		remove()
		return "", nil, err
	}
	return dir, remove, nil
}

// agyMarkRoot makes dir a repository root for agy. agy reads workspace
// configuration from its working directory and from every directory above it
// up to the root of the repository that holds it. The home is made under the
// temp directory, and a temp directory can be shared with the agents. The
// three entries here are what agy takes for a repository, so its search ends
// in the home, which holds no configuration.
func agyMarkRoot(dir string) error {
	git := filepath.Join(dir, ".git")
	for _, sub := range []string{"objects", "refs"} {
		if err := os.MkdirAll(filepath.Join(git, sub), 0o700); err != nil {
			return err
		}
	}
	return os.WriteFile(filepath.Join(git, "HEAD"), []byte("ref: refs/heads/main\n"), 0o600)
}

// agyEnv is the environment of one agy run. home is the directory from
// agyRunHome, never src.Home.
func agyEnv(src Source, bin, home string) []string {
	path := src.env("PATH")
	if path == "" {
		path = "/usr/local/bin:/usr/bin:/bin"
	}
	if dir := filepath.Dir(bin); dir != "." && !strings.Contains(":"+path+":", ":"+dir+":") {
		path = dir + ":" + path
	}
	env := []string{"HOME=" + home, "PATH=" + path, "TERM=dumb", "NO_COLOR=1", "CI=1"}
	for k, v := range src.Env {
		// The XDG directories of a source are in its home, and agy reads its
		// own files under them, so they would lead it back there.
		if k == "HOME" || k == "PATH" || strings.HasPrefix(k, "XDG_") {
			continue
		}
		env = append(env, k+"="+v)
	}
	return env
}

var loginHints = []string{"log in", "login", "sign in", "sign-in", "authenticate", "not authenticated", "unauthenticated", "oauth"}

func looksLikeLogin(out []byte) bool {
	s := strings.ToLower(string(out))
	for _, h := range loginHints {
		if strings.Contains(s, h) {
			return true
		}
	}
	return false
}

func agyFetch(ctx context.Context, p *Prober, src Source, c credential) Reading {
	bin := firstNonEmpty(p.AgyPath, src.env("CCLEFT_AGY"), "agy")
	look := p.LookPath
	if look == nil {
		look = exec.LookPath
	}
	resolved, err := look(bin)
	if err != nil {
		return fail(Agy, StateError, "not_installed", fmt.Errorf("agy binary not found: %w", err))
	}
	// No private home means no run: falling back to the source home would run
	// what that home configures.
	home, remove, err := agyRunHome(src)
	if err != nil {
		return fail(Agy, StateError, "scratch_home", fmt.Errorf("agy was not run: making a private home for it failed: %w", err))
	}
	defer remove()
	// The default runner also starts agy inside the private home, so nothing
	// above the caller's working directory is read as agy configuration.
	run := p.Exec
	if run == nil {
		run = execIn(home)
	}
	out, err := run(ctx, agyEnv(src, resolved, home), resolved, "--print", "/usage", "--output-format", "json")
	jsonPart := extractJSON(out)
	if err != nil && jsonPart == nil {
		if looksLikeLogin(out) {
			return fail(Agy, StateAuthRequired, "login_required", fmt.Errorf("agy asked for a login: %s", snippet(out)))
		}
		if ctx.Err() != nil {
			r := fail(Agy, StateError, "timeout", fmt.Errorf("agy /usage did not finish within %s: %v", p.timeout(Agy), err))
			return r
		}
		return fail(Agy, StateError, "exit_status", fmt.Errorf("agy /usage: %v: %s", err, snippet(out)))
	}
	if jsonPart == nil {
		if looksLikeLogin(out) {
			return fail(Agy, StateAuthRequired, "login_required", fmt.Errorf("agy asked for a login: %s", snippet(out)))
		}
		return fail(Agy, StateError, "schema", fmt.Errorf("agy /usage printed no JSON envelope: %s", snippet(out)))
	}
	return parseAgyUsage(jsonPart)
}

// extractJSON returns the outermost {...} object in CLI output that may carry
// banner lines before or after it.
func extractJSON(out []byte) []byte {
	i := bytes.IndexByte(out, '{')
	j := bytes.LastIndexByte(out, '}')
	if i < 0 || j < i {
		return nil
	}
	return out[i : j+1]
}

type agyEnvelope struct {
	Status   string `json:"status"`
	Response string `json:"response"`
	Error    any    `json:"error"`
	Command  *struct {
		Name string `json:"name"`
		Data *struct {
			Groups []struct {
				Name    string `json:"name"`
				Buckets []*struct {
					ID                string  `json:"id"`
					Name              string  `json:"name"`
					Window            string  `json:"window"`
					RemainingFraction flexNum `json:"remaining_fraction"`
					ResetTime         any     `json:"reset_time"`
				} `json:"buckets"`
			} `json:"groups"`
		} `json:"data"`
	} `json:"command"`
}

func agyKind(window string) Kind {
	switch strings.ToLower(window) {
	case "5h", "five_hour", "short":
		return KindFiveHour
	case "daily", "day", "24h":
		return KindDaily
	case "weekly", "seven_day", "7d":
		return KindWeekly
	case "monthly":
		return KindMonthly
	}
	return Kind(strings.ToLower(window))
}

func parseAgyUsage(b []byte) Reading {
	var env agyEnvelope
	if err := json.Unmarshal(b, &env); err != nil {
		return fail(Agy, StateError, "schema", fmt.Errorf("agy /usage envelope: %w", err))
	}
	if env.Status != "" && env.Status != "SUCCESS" {
		detail := fmt.Sprintf("agy /usage status %q: %s", env.Status, snippet([]byte(env.Response)))
		if looksLikeLogin([]byte(env.Response)) || looksLikeLogin([]byte(fmt.Sprint(env.Error))) {
			return fail(Agy, StateAuthRequired, "login_required", errors.New(detail))
		}
		return fail(Agy, StateError, "status_"+strings.ToLower(env.Status), errors.New(detail))
	}
	if env.Command == nil || env.Command.Data == nil || len(env.Command.Data.Groups) == 0 {
		return fail(Agy, StateError, "schema", errors.New("agy /usage: no command.data.groups (unrecognized schema)"))
	}
	if env.Command.Name != "" && env.Command.Name != "usage" {
		return fail(Agy, StateError, "schema", fmt.Errorf("agy /usage: envelope is for command %q", env.Command.Name))
	}
	var ws []Window
	for _, g := range env.Command.Data.Groups {
		for _, bk := range g.Buckets {
			if bk == nil || !bk.RemainingFraction.OK {
				continue
			}
			pool := bk.ID
			if i := strings.IndexByte(pool, '-'); i > 0 {
				pool = pool[:i]
			}
			w := pctWindow(bk.ID, agyKind(bk.Window), 100-bk.RemainingFraction.V*100, parseTime(bk.ResetTime))
			// agy's whole quota is split into model pools (gemini-*, 3p-*);
			// each pool binds, so the account reads limited when any pool is
			// out. Consumers that know their model can filter by Scope.
			w.Scope = pool
			ws = append(ws, w)
		}
	}
	if len(ws) == 0 {
		return fail(Agy, StateError, "schema", errors.New("agy /usage: no bucket carried remaining_fraction (unrecognized schema)"))
	}
	return Reading{Windows: ws}
}
