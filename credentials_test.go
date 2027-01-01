package ccleft

import (
	"os"
	"path/filepath"
	"testing"
)

func TestDetectHomeGeminiCLIHome(t *testing.T) {
	g := t.TempDir()
	if err := os.MkdirAll(filepath.Join(g, ".gemini"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(g, ".gemini", "oauth_creds.json"), []byte(`{}`), 0o600); err != nil {
		t.Fatal(err)
	}
	got := DetectHome(t.TempDir(), map[string]string{"GEMINI_CLI_HOME": g})
	if len(got) != 1 || got[0].Provider != Gemini {
		t.Fatalf("DetectHome = %+v, want the gemini source", got)
	}
	if r := (&Prober{}).Probe(t.Context(), got[0]); r.State != StateUnsupported || r.Cause != "api_shutdown" {
		t.Fatalf("probe = %s/%s", r.State, r.Cause)
	}
}

func TestDetectEnvDoesNotUseGitHubTokens(t *testing.T) {
	for _, k := range []string{"GH_TOKEN", "GITHUB_TOKEN"} {
		if got := DetectEnv(map[string]string{k: "x"}); len(got) != 0 {
			t.Fatalf("%s created sources: %+v", k, got)
		}
	}
	if got := DetectEnv(map[string]string{"COPILOT_GITHUB_TOKEN": "x"}); len(got) != 1 || got[0].Provider != Copilot {
		t.Fatalf("COPILOT_GITHUB_TOKEN: %+v", got)
	}
}

func TestDetectEnvGeminiAPIKeys(t *testing.T) {
	for _, k := range []string{"GEMINI_API_KEY", "GOOGLE_API_KEY"} {
		got := DetectEnv(map[string]string{k: "x"})
		if len(got) != 1 || got[0].Provider != Gemini {
			t.Fatalf("%s: DetectEnv = %+v, want the gemini source", k, got)
		}
		if r := (&Prober{}).Probe(t.Context(), got[0]); r.State != StateUnsupported || r.Cause != "api_key_login" {
			t.Fatalf("%s: probe = %s/%s", k, r.State, r.Cause)
		}
	}
}

// Every registered provider declares its credential location, and every
// declared env-detect key is also a credential key.
func TestCredentialSpecsCoverRegisteredProviders(t *testing.T) {
	for _, p := range RegisteredProviders() {
		s, ok := credentialSpecs[p]
		if !ok {
			t.Fatalf("%s has no credential spec", p)
		}
		if s.detect == nil && len(s.envDetect) == 0 {
			t.Errorf("%s can never be detected", p)
		}
		keys := map[string]bool{}
		for _, k := range s.keys {
			keys[k] = true
		}
		for _, k := range s.envDetect {
			if !keys[k] {
				t.Errorf("%s: envDetect key %s is not a declared credential key", p, k)
			}
		}
		if s.envOnly && s.detect != nil {
			t.Errorf("%s: env-only provider has a home detector", p)
		}
	}
}

// Setting any declared credential key must change identify's verdict away
// from no_credentials when the source carries it.
func TestDeclaredKeysAreReadByIdentify(t *testing.T) {
	for _, p := range RegisteredProviders() {
		keys, _ := ProviderEnvKeys(p)
		for _, k := range keys {
			r := (&Prober{}).Probe(t.Context(), Source{Provider: p, Home: t.TempDir(), Env: map[string]string{k: "x"}})
			if r.Cause == "no_credentials" {
				t.Errorf("%s: identify ignores declared key %s", p, k)
			}
		}
	}
}
