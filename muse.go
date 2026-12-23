package ccleft

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// Muse (Meta Muse Code): POST https://api.meta.ai/muse-code/key with the
// device-code OAuth access token (dca:...) from ~/.config/muse/auth.json
// ($MUSE_AUTH_PATH, $MUSE_CONFIG_DIR/auth.json, or $XDG_CONFIG_HOME/muse/auth.json).
//
// API-key logins (META_API_KEY, MUSE_API_KEY, or auth.json api_key records)
// and macOS Keychain-only logins without an inline access_token cannot read the
// subscription quota headlessly.

const museBaseURL = "https://api.meta.ai"

var errMuseAPIKey = errors.New("cannot read the subscription quota with a Muse API-key login; only the device-code (OAuth) login exposes it")

func init() {
	register(Muse, impl{identify: museIdentify, fetch: museFetch, cred: credentialSpec{
		order:     7,
		keys:      []string{"META_API_KEY", "MUSE_API_KEY"},
		dirs:      []string{"MUSE_AUTH_PATH", "MUSE_CONFIG_DIR", "XDG_CONFIG_HOME"},
		envDetect: []string{"META_API_KEY", "MUSE_API_KEY"},
		detect:    museDetect,
	}})
}

func museAuthPath(src Source) string {
	if p := src.env("MUSE_AUTH_PATH"); p != "" {
		return p
	}
	if d := src.env("MUSE_CONFIG_DIR"); d != "" {
		return filepath.Join(d, "auth.json")
	}
	if x := src.env("XDG_CONFIG_HOME"); x != "" {
		return filepath.Join(x, "muse", "auth.json")
	}
	return src.path(".config", "muse", "auth.json")
}

func museDetect(src Source) bool {
	return fileExists(museAuthPath(src))
}

type museAuth struct {
	SchemaVersion int `json:"schema_version"`
	Providers     struct {
		Meta *struct {
			Mechanism    string `json:"mechanism"`
			AccessToken  string `json:"access_token"`
			RefreshToken string `json:"refresh_token"`
			ExpiresAt    any    `json:"expires_at"`
			UserEmail    string `json:"user_email"`
			Storage      string `json:"storage"`
			APIKey       string `json:"api_key"`
		} `json:"meta"`
	} `json:"providers"`
}

func museIdentify(p *Prober, src Source) (credential, *Reading) {
	if tok := strings.TrimSpace(src.Credentials); tok != "" {
		if strings.HasPrefix(tok, "dca:") {
			return credential{token: tok, account: fingerprint(Muse, "token:"+tok)}, nil
		}
		r := fail(Muse, StateUnsupported, "api_key_login", errMuseAPIKey)
		return credential{account: fingerprint(Muse, "key:"+tok)}, &r
	}

	if authPath := museAuthPath(src); authPath != "" {
		var af museAuth
		err := readJSON(authPath, &af)
		if err == nil {
			if af.SchemaVersion != 0 && af.SchemaVersion != 1 {
				r := fail(Muse, StateAuthRequired, "no_credentials", fmt.Errorf("%w: %s has unsupported schema_version %d", ErrNoCredentials, authPath, af.SchemaVersion))
				return credential{}, &r
			}
			if m := af.Providers.Meta; m != nil {
				if strings.EqualFold(strings.TrimSpace(m.Mechanism), "oauth") {
					return museIdentifyOAuth(p, authPath, m.AccessToken, m.RefreshToken, m.ExpiresAt, m.UserEmail, m.Storage)
				}
				if k := strings.TrimSpace(m.APIKey); k != "" {
					r := fail(Muse, StateUnsupported, "api_key_login", errMuseAPIKey)
					return credential{account: fingerprint(Muse, "key:"+k)}, &r
				}
			}
		} else if !errors.Is(err, os.ErrNotExist) {
			r := fail(Muse, StateAuthRequired, "no_credentials", fmt.Errorf("%w: %v", ErrNoCredentials, err))
			return credential{}, &r
		}
	}

	if k := firstNonEmpty(src.env("META_API_KEY"), src.env("MUSE_API_KEY")); k != "" {
		k = strings.TrimSpace(k)
		r := fail(Muse, StateUnsupported, "api_key_login", errMuseAPIKey)
		return credential{account: fingerprint(Muse, "key:"+k)}, &r
	}

	r := fail(Muse, StateAuthRequired, "no_credentials", fmt.Errorf("%w: no ~/.config/muse/auth.json or META_API_KEY", ErrNoCredentials))
	return credential{}, &r
}

func museIdentifyOAuth(p *Prober, authPath, rawTok, rawRef string, rawExp any, rawEmail, rawStorage string) (credential, *Reading) {
	email := strings.ToLower(strings.TrimSpace(rawEmail))
	tok := strings.TrimSpace(rawTok)
	ref := strings.TrimSpace(rawRef)
	acct := fingerprint(Muse, "home:"+authPath)
	switch {
	case email != "":
		acct = fingerprint(Muse, "email:"+email)
	case ref != "":
		acct = fingerprint(Muse, "refresh:"+ref)
	case tok != "":
		acct = fingerprint(Muse, "token:"+tok)
	}
	c := credential{token: tok, account: acct}
	if tok == "" {
		if strings.EqualFold(strings.TrimSpace(rawStorage), "keychain") {
			r := fail(Muse, StateAuthRequired, "no_credentials", fmt.Errorf("%w: %s uses keychain storage (not readable headlessly; use TBH_CREDENTIAL_BACKEND=file or pass Source.Credentials)", ErrNoCredentials, authPath))
			return c, &r
		}
		r := fail(Muse, StateAuthRequired, "no_credentials", fmt.Errorf("%w: %s has no OAuth access_token (run muse login)", ErrNoCredentials, authPath))
		return c, &r
	}
	if !strings.HasPrefix(tok, "dca:") {
		if strings.HasPrefix(tok, "LLM_") || strings.HasPrefix(tok, "LLM|") {
			r := fail(Muse, StateUnsupported, "api_key_login", errMuseAPIKey)
			return c, &r
		}
		r := fail(Muse, StateAuthRequired, "invalid_credentials", fmt.Errorf("%s OAuth access_token does not carry the dca: device-code prefix", authPath))
		return c, &r
	}
	if exp := parseTime(rawExp); exp != nil && !exp.After(p.now()) {
		if ref != "" {
			r := fail(Muse, StateAuthRequired, "token_expired", fmt.Errorf("access token expired at %s; refresh token present, muse refreshes on next use (ccleft never refreshes)", exp.UTC().Format(time.RFC3339)))
			r.transient = true
			return c, &r
		}
		r := fail(Muse, StateAuthRequired, "login_expired", fmt.Errorf("access token expired at %s and no refresh token: run muse login", exp.UTC().Format(time.RFC3339)))
		return c, &r
	}
	return c, nil
}

type museWindow struct {
	UsedPercent        flexNum `json:"used_percent"`
	WindowDurationMins flexNum `json:"window_duration_mins"`
	ResetsAt           any     `json:"resets_at"`
}

type museKeyResp struct {
	RequirePayment *bool  `json:"require_payment"`
	IsSubsActive   *bool  `json:"is_subs_active"`
	SubsTierName   string `json:"subs_tier_name"`
	SubsUsage      *struct {
		Window *museWindow `json:"window"`
		Weekly *museWindow `json:"weekly"`
	} `json:"subs_usage"`
}

func museFetch(ctx context.Context, p *Prober, src Source, c credential) Reading {
	req, r := providerRequest(Muse, http.MethodPost, p.endpoint(Muse, museBaseURL)+"/muse-code/key", bytes.NewReader([]byte("{}")))
	if r != nil {
		return *r
	}
	req.Header.Set("Authorization", "Bearer "+c.token)
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("x-api-version", "1.0.0")
	var resp museKeyResp
	if r := p.httpJSON(ctx, Muse, req, &resp); r != nil {
		if r.Cause == "http_401" || r.Cause == "http_403" {
			r.Message += " (token rejected; run muse login)"
		}
		return *r
	}
	return parseMuseKey(resp)
}

func parseMuseKey(resp museKeyResp) Reading {
	plan := strings.TrimSpace(resp.SubsTierName)
	if resp.RequirePayment != nil && *resp.RequirePayment {
		r := fail(Muse, StateUnsupported, "payment_required", errors.New("the Muse Code account requires a payment method"))
		r.Plan = plan
		return r
	}
	if resp.IsSubsActive == nil {
		r := fail(Muse, StateError, "schema", errors.New("muse /muse-code/key: missing is_subs_active (unrecognized schema)"))
		r.Plan = plan
		return r
	}
	if !*resp.IsSubsActive {
		r := fail(Muse, StateUnsupported, "no_subscription", errors.New("the Muse Code account has no active subscription"))
		r.Plan = plan
		return r
	}
	if resp.SubsUsage == nil {
		r := fail(Muse, StateError, "no_usage_windows", errors.New("muse /muse-code/key: active subscription omitted subs_usage (occurs when the 5-hour window is idle)"))
		r.Plan = plan
		return r
	}
	var ws []Window
	if w := resp.SubsUsage.Window; w != nil && w.UsedPercent.OK {
		kind := KindFiveHour
		if w.WindowDurationMins.OK && w.WindowDurationMins.V > 0 {
			kind = codexKind(w.WindowDurationMins.V, KindFiveHour)
		}
		ws = append(ws, pctWindow(string(kind), kind, w.UsedPercent.V, parseTime(w.ResetsAt)))
	}
	if w := resp.SubsUsage.Weekly; w != nil && w.UsedPercent.OK {
		ws = append(ws, pctWindow("weekly", KindWeekly, w.UsedPercent.V, parseTime(w.ResetsAt)))
	}
	if len(ws) == 0 {
		r := fail(Muse, StateError, "schema", errors.New("muse /muse-code/key: subs_usage carried no window percentage (unrecognized schema)"))
		r.Plan = plan
		return r
	}
	return Reading{Plan: plan, Windows: ws, State: deriveState(ws)}
}
