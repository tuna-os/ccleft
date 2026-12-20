package ccleft

import (
	"encoding/json"
	"fmt"
	"math"
	"strconv"
	"strings"
	"time"
)

// flexNum decodes a JSON number, a numeric string, or null. Upstream schemas
// drift between the two (codex credits.balance is "0" on one day and 0 on
// another); a fixed Go type turns that into a hard parse failure.
type flexNum struct {
	V  float64
	OK bool
}

func (f *flexNum) UnmarshalJSON(b []byte) error {
	s := strings.TrimSpace(string(b))
	if s == "null" || s == "" {
		*f = flexNum{}
		return nil
	}
	if strings.HasPrefix(s, `"`) {
		var str string
		if err := json.Unmarshal(b, &str); err != nil {
			return err
		}
		str = strings.TrimSpace(str)
		if str == "" {
			*f = flexNum{}
			return nil
		}
		v, err := strconv.ParseFloat(str, 64)
		if err != nil {
			return fmt.Errorf("flexNum: %q is not numeric", str)
		}
		if math.IsNaN(v) || math.IsInf(v, 0) {
			return fmt.Errorf("flexNum: %q is not finite", str)
		}
		*f = flexNum{V: v, OK: true}
		return nil
	}
	if s == "true" || s == "false" {
		return fmt.Errorf("flexNum: boolean %s is not numeric", s)
	}
	v, err := strconv.ParseFloat(s, 64)
	if err != nil {
		return err
	}
	if math.IsNaN(v) || math.IsInf(v, 0) {
		return fmt.Errorf("flexNum: %s is not finite", s)
	}
	*f = flexNum{V: v, OK: true}
	return nil
}

func (f flexNum) ptr() *float64 {
	if !f.OK {
		return nil
	}
	return f64(f.V)
}

// maxEpochMillis is 9999-12-31T23:59:59Z in epoch milliseconds.
const maxEpochMillis = 253402300799000

// parseTime accepts RFC3339 strings, epoch seconds or epoch milliseconds.
func parseTime(v any) *time.Time {
	var t time.Time
	switch x := v.(type) {
	case string:
		x = strings.TrimSpace(x)
		if x == "" {
			return nil
		}
		for _, layout := range []string{time.RFC3339Nano, time.RFC3339, "2006-01-02T15:04:05", "2006-01-02"} {
			if pt, err := time.Parse(layout, x); err == nil {
				t = pt
				break
			}
		}
		if t.IsZero() {
			if n, err := strconv.ParseFloat(x, 64); err == nil {
				return parseTime(n)
			}
			return nil
		}
	case float64:
		// Reject NaN, Inf and anything past year 9999 (the JSON-encodable
		// range) before converting to int64.
		if math.IsNaN(x) || x <= 0 || x > maxEpochMillis {
			return nil
		}
		if x > 1e12 {
			t = time.UnixMilli(int64(x))
		} else {
			if x > maxEpochMillis/1000 {
				return nil
			}
			sec := int64(x)
			t = time.Unix(sec, int64((x-float64(sec))*1e9))
		}
	case int64:
		return parseTime(float64(x))
	case flexNum:
		if !x.OK {
			return nil
		}
		return parseTime(x.V)
	default:
		return nil
	}
	t = t.UTC()
	return &t
}
