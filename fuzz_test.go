package ccleft

import (
	"encoding/json"
	"math"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func FuzzFlexNum(f *testing.F) {
	for _, s := range []string{`0`, `"0"`, `null`, `""`, `1.5e3`, `"  7 "`, `true`, `"abc"`, `[]`, `{}`, `1e999`, `"NaN"`} {
		f.Add([]byte(s))
	}
	f.Fuzz(func(t *testing.T, b []byte) {
		var n flexNum
		if err := n.UnmarshalJSON(b); err == nil && n.OK && (math.IsNaN(n.V) || math.IsInf(n.V, 0)) {
			t.Fatalf("non-finite accepted: %q -> %v", b, n.V)
		}
		var w struct{ N flexNum }
		_ = json.Unmarshal(b, &w)
		_ = n.ptr()
	})
}

func FuzzParseTime(f *testing.F) {
	for _, s := range []string{"2026-01-02T03:04:05Z", "2026-01-02", "1700000000", "1700000000000", "", "-1", "NaN", "Inf", "1e308"} {
		f.Add(s, 0.0)
	}
	f.Add("", 1.7e9)
	f.Add("", 1e300)
	f.Fuzz(func(t *testing.T, s string, x float64) {
		for _, in := range []any{s, x, int64(x), flexNum{V: x, OK: true}} {
			if got := parseTime(in); got != nil {
				if _, err := json.Marshal(got); err != nil {
					t.Fatalf("parseTime(%v) not marshalable: %v", in, err)
				}
			}
		}
	})
}

func FuzzMaskSecrets(f *testing.F) {
	for _, s := range []string{"Authorization: Bearer abc.def", `{"k":"sk-abc123","x":1}`, "ghp_abc,gho_def ghu_x", "github_pat_11AAA", "ksk_zzz", "Bearer ", "plain"} {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, s string) {
		out := maskSecrets(s)
		for _, p := range secretPrefixes {
			for i := 0; ; {
				k := strings.Index(out[i:], p)
				if k < 0 {
					break
				}
				e := i + k + len(p)
				if e < len(out) && out[e] != ' ' && out[e] != '"' && out[e] != ',' {
					t.Fatalf("token pattern %q left in %q (input %q)", p, out, s)
				}
				i = i + k + 1
			}
		}
	})
}

func FuzzSnippet(f *testing.F) {
	f.Add([]byte(`{"error":"bad token Bearer abc"}`))
	f.Add([]byte(strings.Repeat("é ", 400)))
	f.Add([]byte("\n\t  \x00\xff"))
	f.Fuzz(func(t *testing.T, b []byte) {
		out := snippet(b)
		// 300 bytes + ellipsis, with each 3-byte prefix possibly masked to 10.
		if len(out) > 1024 {
			t.Fatalf("snippet too long: %d bytes", len(out))
		}
	})
}

func FuzzParseRetryAfter(f *testing.F) {
	for _, s := range []string{"", "0", "-5", "30", "1.5", "Wed, 21 Oct 2026 07:28:00 GMT", "NaN", "Inf", "1e30", "9223372036854775807"} {
		f.Add(s)
	}
	now := time.Date(2026, 10, 21, 7, 0, 0, 0, time.UTC)
	f.Fuzz(func(t *testing.T, s string) {
		if d := ParseRetryAfter(s, now); d < 0 || d > maxRetryAfter {
			t.Fatalf("duration %v out of range for %q", d, s)
		}
	})
}

// decodeProviderPayload runs b through each provider's decoder and parser,
// the way the matching fetch does after the HTTP call.
func decodeProviderPayload(t *testing.T, b []byte) {
	var raw map[string]json.RawMessage
	if json.Unmarshal(b, &raw) == nil {
		r, _ := parseClaudeUsage(raw)
		mustMarshal(t, r)
	}
	var cu codexUsage
	if json.Unmarshal(b, &cu) == nil {
		mustMarshal(t, parseCodexUsage(cu, time.Unix(1_700_000_000, 0)))
	}
	var pu copilotUser
	if json.Unmarshal(b, &pu) == nil {
		_ = parseCopilotUser(pu)
	}
	var db deepSeekBalance
	if json.Unmarshal(b, &db) == nil {
		_ = parseDeepSeekBalance(db)
	}
	var kr kiroResp
	if json.Unmarshal(b, &kr) == nil {
		_ = parseKiroUsage(kr)
	}
	_ = parseAgyUsage(b)
}

func FuzzProviderDecoders(f *testing.F) {
	files, _ := filepath.Glob("testdata/*.json")
	for _, fn := range files {
		if b, err := os.ReadFile(fn); err == nil {
			f.Add(b)
		}
	}
	for _, s := range []string{`{}`, `null`, `[]`, `{"status":"ERROR","response":"x"}`} {
		f.Add([]byte(s))
	}
	f.Fuzz(decodeProviderPayload)
}

// FuzzCredentialParsers feeds arbitrary bytes to the parsers that read
// untrusted agent-home credential files, JWT payloads and gh hosts.yml.
func FuzzCredentialParsers(f *testing.F) {
	for _, name := range []string{"agy_oauth_token.json", "muse_auth.json"} {
		if b, err := os.ReadFile(filepath.Join("testdata", name)); err == nil {
			f.Add(b, "jwt")
		}
	}
	f.Add([]byte(`{"claudeAiOauth":{"accessToken":"a","refreshToken":"r","expiresAt":1}}`), "e30.e30.sig")
	f.Add([]byte("github.com:\n  oauth_token: gho_x\n"), "a.b")
	f.Add([]byte(`{"tokens":{"access_token":"t"}}`), "")
	f.Fuzz(func(t *testing.T, data []byte, tok string) {
		jwtClaims(tok)
		jwtClaims("x." + tok + ".y")
		home := t.TempDir()
		write := func(rel string) {
			p := filepath.Join(home, rel)
			if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(p, data, 0o600); err != nil {
				t.Fatal(err)
			}
		}
		write(".gemini/oauth_token.json")
		write(".claude/.credentials.json")
		write(".claude.json")
		write(".codex/auth.json")
		write(".config/github-copilot/apps.json")
		write(".config/github-copilot/hosts.json")
		write(".config/gh/hosts.yml")
		write(".config/muse/auth.json")
		agyAccount(filepath.Join(home, ".gemini/oauth_token.json"), home)
		p := &Prober{}
		for _, prov := range []Provider{Claude, Codex, Copilot, Muse} {
			src := Source{Provider: prov, Home: home}
			switch prov {
			case Claude:
				claudeIdentify(p, src)
			case Codex:
				codexIdentify(p, src)
			case Copilot:
				copilotIdentify(p, src)
			case Muse:
				museIdentify(p, src)
			}
		}
		codexIdentify(p, Source{Provider: Codex, Home: home, Credentials: tok})
	})
}

func mustMarshal(t *testing.T, v any) {
	t.Helper()
	if _, err := json.Marshal(v); err != nil {
		t.Fatalf("result not JSON-encodable: %v", err)
	}
}
