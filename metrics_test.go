package ccleft

import (
	"bytes"
	"strings"
	"testing"
)

// escapeLabel must follow the Prometheus text-format rules for label values:
// backslash, double quote and newline are escaped, everything else is kept.
func TestEscapeLabel(t *testing.T) {
	for _, tc := range []struct{ in, want string }{
		{"plain", "plain"},
		{"", ""},
		{`a"b`, `a\"b`},
		{`a\b`, `a\\b`},
		{"a\nb", `a\nb`},
		// The backslash is escaped first, so the backslashes added for the
		// quote and the newline are not doubled again.
		{`\"`, `\\\"`},
		{"\\\n", `\\\n`},
		{`C:\path "x"` + "\n", `C:\\path \"x\"\n`},
	} {
		if got := escapeLabel(tc.in); got != tc.want {
			t.Errorf("escapeLabel(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
}

// A label value carrying upstream text (here the cause) must not be able to
// break out of its quotes or split a series across lines.
func TestWritePrometheusEscapesHostileLabelValues(t *testing.T) {
	var buf bytes.Buffer
	err := WritePrometheus(&buf, []Reading{{
		Provider: Claude,
		Account:  "acct",
		State:    StateError,
		Cause:    "bad \"gateway\"\nHTTP\\1.1",
	}})
	if err != nil {
		t.Fatal(err)
	}
	want := `ccleft_info{provider="claude",account="acct",plan="",cause="bad \"gateway\"\nHTTP\\1.1"} 1`
	if !strings.Contains(buf.String(), want+"\n") {
		t.Fatalf("missing %q in:\n%s", want, buf.String())
	}
	for _, line := range strings.Split(strings.TrimSuffix(buf.String(), "\n"), "\n") {
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		if !strings.HasPrefix(line, "ccleft_") {
			t.Fatalf("label value split a series across lines: %q", line)
		}
	}
}

func TestPrometheusAgentLabelOnlyWhenConfigured(t *testing.T) {
	var b strings.Builder
	rs := []Reading{
		{Provider: Claude, Account: "a1", State: StateOK, Agents: []string{"amy", "zed"}},
		{Provider: Codex, Account: "a2", State: StateOK},
	}
	if err := WritePrometheus(&b, rs); err != nil {
		t.Fatal(err)
	}
	out := b.String()
	if !strings.Contains(out, `ccleft_stale{provider="claude",account="a1",agent="amy,zed"} 0`) {
		t.Fatalf("missing agent label:\n%s", out)
	}
	if !strings.Contains(out, `ccleft_stale{provider="codex",account="a2"} 0`) {
		t.Fatalf("unconfigured reading changed:\n%s", out)
	}
}

// Merge keeps readings without an account separate, so two credential-less
// homes of one provider reach WritePrometheus with identical label sets. The
// exposition must carry each metric+label set at most once, or a scrape can
// be rejected as a whole.
func TestWritePrometheusNoDuplicateSeriesForAccountlessReadings(t *testing.T) {
	var buf bytes.Buffer
	err := WritePrometheus(&buf, []Reading{
		{Provider: Claude, State: StateAuthRequired, Homes: []string{"/tmp/h1"}},
		{Provider: Claude, State: StateAuthRequired, Homes: []string{"/tmp/h2"}},
	})
	if err != nil {
		t.Fatal(err)
	}
	seen := map[string]bool{}
	for _, line := range strings.Split(strings.TrimSuffix(buf.String(), "\n"), "\n") {
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		series := line[:strings.LastIndexByte(line, ' ')]
		if seen[series] {
			t.Errorf("duplicate series %s in:\n%s", series, buf.String())
		}
		seen[series] = true
	}
	if !seen[`ccleft_state{provider="claude",account="",state="auth_required"}`] {
		t.Errorf("accountless reading missing from:\n%s", buf.String())
	}
}
