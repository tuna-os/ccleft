package ccleft

import (
	"encoding/json"
	"strings"
	"testing"
	"time"
	"unicode/utf8"
)

func FuzzFlexNum(f *testing.F) {
	for _, s := range []string{`0`, `"0"`, `null`, `""`, `1.5e3`, `"  7 "`, `true`, `"abc"`, `[]`, `{}`, `1e999`, `"NaN"`} {
		f.Add([]byte(s))
	}
	f.Fuzz(func(t *testing.T, b []byte) {
		var n flexNum
		_ = n.UnmarshalJSON(b)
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
		parseTime(s)
		parseTime(x)
		parseTime(int64(x))
		parseTime(flexNum{V: x, OK: true})
	})
}

var secretPrefixes = []string{"Bearer ", "ksk_", "sk-", "ghp_", "gho_", "ghu_", "github_pat_"}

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
		// 300 bytes + ellipsis (3 bytes); masking only shrinks a masked token
		// to "<redacted>" (10 bytes), so allow for one per 3+ bytes.
		if len(out) > 303+len(b) {
			t.Fatalf("unbounded snippet: %d bytes", len(out))
		}
		if len(b) > 0 && len(out) > 3*303 {
			t.Fatalf("snippet too long: %d bytes", len(out))
		}
		_ = utf8.ValidString(out)
	})
}

func FuzzParseRetryAfter(f *testing.F) {
	for _, s := range []string{"", "0", "-5", "30", "1.5", "Wed, 21 Oct 2026 07:28:00 GMT", "NaN", "Inf", "1e30", "9223372036854775807"} {
		f.Add(s)
	}
	now := time.Date(2026, 10, 21, 7, 0, 0, 0, time.UTC)
	f.Fuzz(func(t *testing.T, s string) {
		if d := ParseRetryAfter(s, now); d < 0 {
			t.Fatalf("negative duration %v for %q", d, s)
		}
	})
}
