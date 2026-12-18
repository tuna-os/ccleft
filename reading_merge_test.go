package ccleft

import (
	"errors"
	"testing"
	"time"
)

func fptr(v float64) *float64 { return &v }

func TestWindowDepleted(t *testing.T) {
	cases := []struct {
		name string
		w    Window
		want bool
	}{
		{"nothing measured", Window{}, false},
		{"remaining zero", Window{Remaining: fptr(0)}, true},
		{"remaining negative", Window{Remaining: fptr(-3)}, true},
		{"remaining left", Window{Remaining: fptr(1)}, false},
		{"pct zero", Window{RemainingPct: fptr(0)}, true},
		{"pct left", Window{RemainingPct: fptr(12.5)}, false},
		// Remaining is the more exact figure; RemainingPct is only the fallback.
		{"remaining wins over pct when left", Window{Remaining: fptr(5), RemainingPct: fptr(0)}, false},
		{"remaining wins over pct when empty", Window{Remaining: fptr(0), RemainingPct: fptr(40)}, true},
		// Used and Limit alone do not make a window depleted.
		{"used at limit without remaining", Window{Used: fptr(10), Limit: fptr(10)}, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := tc.w.Depleted(); got != tc.want {
				t.Fatalf("Depleted() = %v, want %v", got, tc.want)
			}
		})
	}
}

func TestProbeErrorMessageAndUnwrap(t *testing.T) {
	bare := &ProbeError{Provider: Claude, State: StateAuthRequired, Cause: "token_expired"}
	if got, want := bare.Error(), "claude: auth_required (token_expired)"; got != want {
		t.Fatalf("Error() = %q, want %q", got, want)
	}
	if bare.Unwrap() != nil {
		t.Fatalf("Unwrap() = %v, want nil", bare.Unwrap())
	}

	cause := errors.New("boom")
	wrapped := &ProbeError{Provider: Codex, State: StateError, Cause: "http_500", Err: cause}
	if got, want := wrapped.Error(), "codex: error (http_500): boom"; got != want {
		t.Fatalf("Error() = %q, want %q", got, want)
	}
	if !errors.Is(wrapped, cause) {
		t.Fatal("errors.Is does not reach the wrapped cause")
	}
}

func TestMergeRankOrdering(t *testing.T) {
	cases := []struct {
		name string
		r    Reading
		want int
	}{
		{"fresh quota", Reading{State: StateOK}, 3},
		{"fresh exhausted", Reading{State: StateExhausted}, 3},
		{"stale quota", Reading{State: StateLimited, Stale: true}, 2},
		{"error beats auth", Reading{State: StateError}, 1},
		{"rate limited beats auth", Reading{State: StateRateLimited}, 1},
		{"auth required", Reading{State: StateAuthRequired}, 0},
		// Stale only matters for a state that carries quota.
		{"stale auth required", Reading{State: StateAuthRequired, Stale: true}, 0},
	}
	for _, tc := range cases {
		if got := mergeRank(tc.r); got != tc.want {
			t.Errorf("%s: mergeRank = %d, want %d", tc.name, got, tc.want)
		}
	}
}

func TestMergeKeepsBestReadingOfOneAccount(t *testing.T) {
	srcs := []Source{{Home: "/h/a"}, {Home: "/h/b"}, {Home: "/h/c"}}
	rs := []Reading{
		{Provider: Claude, Account: "acct", State: StateAuthRequired},
		{Provider: Claude, Account: "acct", State: StateOK},
		{Provider: Claude, Account: "acct", State: StateLimited, Stale: true},
	}
	out := Merge(srcs, rs)
	if len(out) != 1 {
		t.Fatalf("got %d readings, want 1: %+v", len(out), out)
	}
	if out[0].State != StateOK || out[0].Stale {
		t.Fatalf("kept %+v, want the fresh ok reading", out[0])
	}
	if got := out[0].Homes; len(got) != 3 || got[0] != "/h/a" || got[1] != "/h/b" || got[2] != "/h/c" {
		t.Fatalf("Homes = %v, want all three sorted", got)
	}
}

func TestMergeFirstSourceWinsAmongEquals(t *testing.T) {
	srcs := []Source{{Label: "first"}, {Label: "second"}}
	rs := []Reading{
		{Provider: Codex, Account: "acct", State: StateOK, Cause: "first"},
		{Provider: Codex, Account: "acct", State: StateOK, Cause: "second"},
	}
	out := Merge(srcs, rs)
	if len(out) != 1 || out[0].Cause != "first" {
		t.Fatalf("got %+v, want the first source's reading", out)
	}
}

func TestMergeKeepsAccountlessReadingsApart(t *testing.T) {
	srcs := []Source{{Label: "one"}, {Label: "two"}}
	rs := []Reading{
		{Provider: Claude, State: StateAuthRequired},
		{Provider: Claude, State: StateAuthRequired},
	}
	out := Merge(srcs, rs)
	if len(out) != 2 {
		t.Fatalf("got %d readings, want 2: readings without a credential must not collapse", len(out))
	}
}

func TestMergeDedupesRepeatedHomeAndFallsBackToEnv(t *testing.T) {
	srcs := []Source{{Home: "/h/a"}, {Home: "/h/a"}, {}}
	rs := []Reading{
		{Provider: Claude, Account: "acct", State: StateOK},
		{Provider: Claude, Account: "acct", State: StateOK},
		{Provider: Claude, Account: "acct", State: StateOK},
	}
	out := Merge(srcs, rs)
	if len(out) != 1 {
		t.Fatalf("got %d readings, want 1", len(out))
	}
	if got := out[0].Homes; len(got) != 2 || got[0] != "/h/a" || got[1] != "env" {
		t.Fatalf("Homes = %v, want [/h/a env]", got)
	}
}

func TestMinIntervalSlack(t *testing.T) {
	cases := []struct {
		in, want time.Duration
	}{
		{0, 0},
		{time.Minute, 3 * time.Second},
		{5 * time.Minute, 15 * time.Second},
		{10 * time.Minute, 30 * time.Second},
		{time.Hour, 30 * time.Second}, // capped
	}
	for _, tc := range cases {
		if got := minIntervalSlack(tc.in); got != tc.want {
			t.Errorf("minIntervalSlack(%v) = %v, want %v", tc.in, got, tc.want)
		}
	}
}

func TestClientMinIntervalPrecedence(t *testing.T) {
	c := &Client{MinInterval: map[Provider]time.Duration{Codex: 7 * time.Second}}
	if got := c.minInterval(Codex); got != 7*time.Second {
		t.Fatalf("override: got %v, want 7s", got)
	}
	if got := c.minInterval(Claude); got != DefaultMinInterval[Claude] {
		t.Fatalf("default: got %v, want %v", got, DefaultMinInterval[Claude])
	}
	if got := c.minInterval(Provider("unlisted")); got != time.Minute {
		t.Fatalf("fallback: got %v, want 1m", got)
	}
}

func TestMergeCollectsAgentsOfOneAccount(t *testing.T) {
	srcs := []Source{{Home: "/h/a", Agent: "zed"}, {Home: "/h/b", Agent: "amy"}, {Home: "/h/c", Agent: "zed"}, {Home: "/h/d"}}
	rs := make([]Reading, len(srcs))
	for i := range rs {
		rs[i] = Reading{Provider: Claude, Account: "acct", State: StateOK}
	}
	out := Merge(srcs, rs)
	if len(out) != 1 {
		t.Fatalf("got %d readings, want 1", len(out))
	}
	if got := out[0].Agents; len(got) != 2 || got[0] != "amy" || got[1] != "zed" {
		t.Fatalf("Agents = %v, want [amy zed]", got)
	}
	out = Merge([]Source{{Home: "/h/a"}}, rs[:1])
	if out[0].Agents != nil {
		t.Fatalf("Agents = %v, want nil when unconfigured", out[0].Agents)
	}
}
