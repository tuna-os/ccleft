package ccleft

import (
	"encoding/json"
	"testing"
	"time"
)

func TestParseTimeAcceptedForms(t *testing.T) {
	noon := time.Date(2026, 9, 27, 16, 0, 0, 0, time.UTC)
	midnight := time.Date(2026, 9, 27, 0, 0, 0, 0, time.UTC)
	cases := []struct {
		name string
		in   any
		want time.Time
	}{
		{"zoneless datetime is read as UTC", "2026-09-27T16:00:00", noon},
		{"date only is midnight UTC", "2026-09-27", midnight},
		{"surrounding space is trimmed", "  2026-09-27T16:00:00Z  ", noon},
		{"offset is normalised to UTC", "2026-09-27T18:00:00+02:00", noon},
		{"int64 epoch seconds", noon.Unix(), noon},
		{"flexNum epoch seconds", flexNum{V: float64(noon.Unix()), OK: true}, noon},
		{"flexNum epoch milliseconds", flexNum{V: float64(noon.UnixMilli()), OK: true}, noon},
		{"fractional epoch seconds keep the fraction", float64(noon.Unix()) + 0.5, noon.Add(500 * time.Millisecond)},
	}
	for _, c := range cases {
		got := parseTime(c.in)
		if got == nil {
			t.Fatalf("%s: parseTime(%v) = nil", c.name, c.in)
		}
		if !got.Equal(c.want) || got.Location() != time.UTC {
			t.Fatalf("%s: parseTime(%v) = %v, want %v in UTC", c.name, c.in, got, c.want)
		}
	}
}

func TestParseTimeRejectsUnusableValues(t *testing.T) {
	for name, in := range map[string]any{
		"empty string":     "",
		"blank string":     "   ",
		"prose":            "soon",
		"zero seconds":     float64(0),
		"negative seconds": float64(-5),
		"zero int64":       int64(0),
		"absent flexNum":   flexNum{},
		"bool":             true,
		"nil":              nil,
		"unsupported int":  42,
	} {
		if got := parseTime(in); got != nil {
			t.Fatalf("%s: parseTime(%v) = %v, want nil", name, in, got)
		}
	}
}

func TestFlexNumRejectsBooleansAndAbsentPtr(t *testing.T) {
	var v struct{ A flexNum }
	for _, body := range []string{`{"A":true}`, `{"A":false}`, `{"A":[1]}`} {
		if err := json.Unmarshal([]byte(body), &v); err == nil {
			t.Fatalf("%s must not decode as a number", body)
		}
	}
	if err := json.Unmarshal([]byte(`{"A":"  7 "}`), &v); err != nil || !v.A.OK || v.A.V != 7 {
		t.Fatalf("padded numeric string: %+v, %v", v.A, err)
	}
	if p := (flexNum{}).ptr(); p != nil {
		t.Fatalf("absent flexNum ptr = %v, want nil", *p)
	}
	if p := (flexNum{V: 0, OK: true}).ptr(); p == nil || *p != 0 {
		t.Fatal("a present zero must survive as a non-nil pointer")
	}
}
