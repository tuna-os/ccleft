package ccleft

import (
	"fmt"
	"math"
	"net/http"
	"strconv"
	"strings"
	"time"
)

// ErrorClass categorizes probe failures for retry/fallback decisions.
type ErrorClass string

const (
	// ErrorTransient: retry-able failure (5xx, timeout, rate limit, network).
	ErrorTransient ErrorClass = "transient"
	// ErrorNotFound: probe resource does not exist (404).
	ErrorNotFound ErrorClass = "not_found"
	// ErrorAuthentication: credential invalid or revoked (401, 403).
	ErrorAuthentication ErrorClass = "authentication"
	// ErrorPermanent: non-retryable client error (4xx except 401/403/429).
	ErrorPermanent ErrorClass = "permanent"
	// ErrorUnknown: could not classify (default fallback).
	ErrorUnknown ErrorClass = "unknown"
)

// ClassifyHTTPResponse categorizes an HTTP response for retry decisions.
// Returns (ErrorClass, shouldRetry, retryAfterSeconds).
//
// This replaces scattered HTTP status checks across provider implementations
// with a unified classification strategy.
func ClassifyHTTPResponse(statusCode int, headers http.Header) (ErrorClass, bool, int) {
	// 5xx: transient server errors, retry-able.
	if statusCode >= 500 && statusCode < 600 {
		return ErrorTransient, true, retryAfterSeconds(headers)
	}

	// Rate limit: explicitly transient and retry-able.
	if statusCode == 429 {
		return ErrorTransient, true, retryAfterSeconds(headers)
	}

	// Authentication failures: permanent (fix credentials or request access).
	if statusCode == 401 || statusCode == 403 {
		return ErrorAuthentication, false, 0
	}

	// Not found: permanent (endpoint/resource does not exist).
	if statusCode == 404 {
		return ErrorNotFound, false, 0
	}

	// Other 4xx: permanent client errors (bad request, conflict, etc).
	if statusCode >= 400 && statusCode < 500 {
		return ErrorPermanent, false, 0
	}

	// 2xx/3xx success codes should not reach this function.
	// If they do, treat as unknown (caller should check for success first).
	return ErrorUnknown, false, 0
}

// ClassifyNetworkError categorizes non-HTTP errors (timeouts, connection failures).
// All network-level errors are treated as transient.
//
// Deprecated: it matches error text, so it disagrees with how ccleft itself
// classifies transport errors (errors.Is against context.DeadlineExceeded in
// the HTTP path). Classify with errors.Is instead.
func ClassifyNetworkError(err error) ErrorClass {
	if err == nil {
		return ErrorUnknown
	}

	// Timeouts, connection resets, DNS failures are transient.
	errStr := err.Error()
	if strings.Contains(errStr, "timeout") ||
		strings.Contains(errStr, "connection") ||
		strings.Contains(errStr, "dial") ||
		strings.Contains(errStr, "EOF") {
		return ErrorTransient
	}

	return ErrorUnknown
}

// retryAfterSeconds extracts the Retry-After header value (seconds).
// Returns 0 if header is absent or unparseable.
func retryAfterSeconds(headers http.Header) int {
	if val := headers.Get("Retry-After"); val != "" {
		// Try parsing as seconds (integer).
		if sec, err := strconv.Atoi(val); err == nil && sec > 0 {
			return sec
		}
		// Could also be an HTTP-date, but for now we ignore it.
	}
	return 0
}

// StateFromErrorClass maps error classification to a Reading State.
//
// Deprecated: an ErrorClass cannot carry the state a provider must report.
// ErrorTransient covers both 429 (StateRateLimited) and 5xx (StateError), and
// a 404 is StateError unless the provider knows its 404 means unsupported.
// This mapping returns StateError for 429 and StateUnsupported for every 404;
// ccleft's own HTTP path maps from the status code instead.
func StateFromErrorClass(ec ErrorClass) State {
	switch ec {
	case ErrorTransient:
		return StateError // Transient errors get StateError (retry via Client)
	case ErrorNotFound:
		return StateUnsupported // Provider endpoint does not exist
	case ErrorAuthentication:
		return StateAuthRequired // Credential issue
	case ErrorPermanent:
		return StateError // Permanent 4xx treated as error (no retry)
	default:
		return StateError
	}
}

func classifyHTTP(pr Provider, resp *http.Response, body []byte, now time.Time) Reading {
	code := resp.StatusCode
	err := fmt.Errorf("HTTP %d: %s", code, snippet(body))
	cause := "http_" + strconv.Itoa(code)

	// Use centralized error classification for consistency across providers.
	ec, isRetryable, _ := ClassifyHTTPResponse(code, resp.Header)

	// Map error class to Reading state. A 404 stays an error here: only a
	// provider that knows what its 404 means may report it as unsupported
	// (copilot's no_copilot).
	var st State
	switch ec {
	case ErrorAuthentication:
		st = StateAuthRequired
	case ErrorTransient:
		if code == http.StatusTooManyRequests {
			st = StateRateLimited
		} else {
			st = StateError
		}
	default:
		st = StateError
	}

	r := fail(pr, st, cause, err)

	// ParseRetryAfter also reads the HTTP-date form, which ClassifyHTTPResponse
	// ignores.
	if isRetryable {
		r.retryAfter = ParseRetryAfter(resp.Header.Get("Retry-After"), now)
	}

	return r
}

// maxRetryAfter caps an upstream Retry-After: an absurd value must not
// suppress polling indefinitely.
const maxRetryAfter = 24 * time.Hour

// ParseRetryAfter parses a Retry-After header (delta-seconds or HTTP-date).
// Returns 0 when absent or unparseable.
func ParseRetryAfter(v string, now time.Time) time.Duration {
	v = strings.TrimSpace(v)
	if v == "" {
		return 0
	}
	if n, err := strconv.ParseFloat(v, 64); err == nil {
		if !(n > 0) || math.IsInf(n, 0) { // also rejects NaN
			return 0
		}
		if n >= maxRetryAfter.Seconds() {
			return maxRetryAfter
		}
		d := time.Duration(n * float64(time.Second))
		if d < 0 {
			return 0
		}
		if d > maxRetryAfter {
			return maxRetryAfter
		}
		return d
	}
	if t, err := http.ParseTime(v); err == nil {
		if d := t.Sub(now); d > 0 {
			if d > maxRetryAfter {
				return maxRetryAfter
			}
			return d
		}
	}
	return 0
}
