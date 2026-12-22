package ccleft

import "testing"

func TestDeriveState(t *testing.T) {
	left := Window{Kind: KindWeekly, Binding: true, Remaining: fptr(1)}
	limited := Window{Kind: KindFiveHour, Binding: true, Remaining: fptr(0)}
	unbound := Window{Kind: KindCredits, Remaining: fptr(0)}
	exhausted := Window{Kind: KindBalance, Binding: true, Remaining: fptr(0)}
	cases := []struct {
		name string
		ws   []Window
		want State
	}{
		{"no windows", nil, StateOK},
		{"headroom left", []Window{left}, StateOK},
		{"depleted window does not bind", []Window{unbound}, StateOK},
		{"depleted resetting window", []Window{limited}, StateLimited},
		{"depleted balance", []Window{exhausted}, StateExhausted},
		// Every window counts, whatever comes before it.
		{"limited after headroom", []Window{left, limited}, StateLimited},
		{"limited after non-binding", []Window{unbound, limited}, StateLimited},
		{"exhausted outranks limited", []Window{limited, exhausted}, StateExhausted},
	}
	for _, tc := range cases {
		if got := deriveState(tc.ws); got != tc.want {
			t.Errorf("%s: deriveState = %q, want %q", tc.name, got, tc.want)
		}
	}
}

func TestClampPct(t *testing.T) {
	for _, tc := range []struct{ in, want float64 }{
		{-5, 0}, {0, 0}, {0.5, 0.5}, {42, 42}, {99.5, 99.5}, {100, 100}, {130, 100},
	} {
		if got := clampPct(tc.in); got != tc.want {
			t.Errorf("clampPct(%v) = %v, want %v", tc.in, got, tc.want)
		}
	}
}

func TestPctWindow(t *testing.T) {
	for _, tc := range []struct{ in, used, remaining float64 }{
		{30, 30, 70}, {-5, 0, 100}, {130, 100, 0},
	} {
		w := pctWindow("weekly", KindWeekly, tc.in, nil)
		if *w.Used != tc.used || *w.UsedPct != tc.used || *w.Limit != 100 ||
			*w.Remaining != tc.remaining || *w.RemainingPct != tc.remaining {
			t.Errorf("pctWindow(%v): used %v (%v%%) of %v, remaining %v (%v%%); want used %v, remaining %v",
				tc.in, *w.Used, *w.UsedPct, *w.Limit, *w.Remaining, *w.RemainingPct, tc.used, tc.remaining)
		}
	}
}

func TestAmountWindow(t *testing.T) {
	for _, tc := range []struct{ used, limit, remaining, usedPct, remainingPct float64 }{
		{50, 200, 150, 25, 75},
		// An overdrawn amount stays exact; only the percentages are clamped.
		{250, 200, -50, 100, 0},
	} {
		w := amountWindow("plan", KindMonthly, tc.used, tc.limit, UnitCredits, nil)
		if *w.Used != tc.used || *w.Limit != tc.limit || *w.Remaining != tc.remaining {
			t.Errorf("amountWindow(%v, %v): used %v of %v, remaining %v, want remaining %v",
				tc.used, tc.limit, *w.Used, *w.Limit, *w.Remaining, tc.remaining)
		}
		if w.UsedPct == nil || w.RemainingPct == nil {
			t.Errorf("amountWindow(%v, %v): percentages missing", tc.used, tc.limit)
		} else if *w.UsedPct != tc.usedPct || *w.RemainingPct != tc.remainingPct {
			t.Errorf("amountWindow(%v, %v): %v%% used, %v%% remaining, want %v%%, %v%%",
				tc.used, tc.limit, *w.UsedPct, *w.RemainingPct, tc.usedPct, tc.remainingPct)
		}
	}

	// A zero limit has no meaningful percentage.
	w := amountWindow("plan", KindMonthly, 0, 0, UnitCredits, nil)
	if w.UsedPct != nil || w.RemainingPct != nil {
		t.Errorf("zero limit: percentages set: %+v", w)
	}
}

func TestReadingBinding(t *testing.T) {
	window := func(id string, binding bool, remainingPct *float64) Window {
		return Window{ID: id, Binding: binding, RemainingPct: remainingPct}
	}
	r := Reading{Windows: []Window{
		window("unbound", false, fptr(1)),
		window("unmeasured", true, nil),
		window("roomy", true, fptr(80)),
		window("tight", true, fptr(20)),
		window("tied", true, fptr(20)),
	}}
	// The first window wins a tie.
	if w, ok := r.Binding(); !ok || w.ID != "tight" {
		t.Errorf("Binding() = %q, %v, want tight", w.ID, ok)
	}
	if w, ok := (Reading{Windows: r.Windows[:2]}).Binding(); ok {
		t.Errorf("Binding() = %q, want none", w.ID)
	}
}

func TestParseProviderInitializesProviders(t *testing.T) {
	saved := Providers
	t.Cleanup(func() { Providers = saved })
	Providers = nil
	if p, err := ParseProvider("claude"); err != nil || p != Claude {
		t.Fatalf("ParseProvider(claude) = %q, %v", p, err)
	}
}
