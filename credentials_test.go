package ccleft

import (
	"path/filepath"
	"reflect"
	"sort"
	"testing"
)

// detectOrder sets the order of detection, so a provider missing from it is
// never detected.
func TestDetectOrderCoversProviders(t *testing.T) {
	got := append([]Provider(nil), detectOrder...)
	sort.Slice(got, func(i, j int) bool { return got[i] < got[j] })
	if !reflect.DeepEqual(got, RegisteredProviders()) {
		t.Fatalf("detectOrder %v, registered %v", detectOrder, RegisteredProviders())
	}
}

// Every variable a provider declares as carrying its credential has to be
// read by its identify: a declared key that identify ignores reports a
// configured login as missing.
func TestDeclaredCredentialEnvIsRead(t *testing.T) {
	for _, p := range RegisteredProviders() {
		loc, ok := ProviderCredentialLocations(p)
		if !ok {
			t.Fatalf("%s: no credential locations", p)
		}
		for _, k := range loc.Env {
			src := Source{Provider: p, Home: t.TempDir(), Env: map[string]string{k: "synthetic-" + k}}
			if _, r := (&Prober{}).Identify(src); r != nil && r.Cause == "no_credentials" {
				t.Errorf("%s with only %s set: %s/%s: %s", p, k, r.State, r.Cause, r.Message)
			}
		}
	}
	if _, ok := ProviderCredentialLocations("no-such-provider"); ok {
		t.Fatal("unknown provider reported locations")
	}
}

func TestEnvOnlyProviders(t *testing.T) {
	var got []Provider
	for _, p := range RegisteredProviders() {
		if loc, _ := ProviderCredentialLocations(p); loc.EnvOnly {
			got = append(got, p)
		}
	}
	if want := []Provider{DeepSeek, Kiro, Muse}; !reflect.DeepEqual(got, want) {
		t.Fatalf("env-only providers %v, want %v", got, want)
	}
}

// geminiIdentify reads the OAuth login under GEMINI_CLI_HOME, so detection
// has to look there too.
func TestDetectHomeHonoursGeminiCLIHome(t *testing.T) {
	home, geminiHome := t.TempDir(), t.TempDir()
	writeFile(t, filepath.Join(geminiHome, ".gemini", "oauth_creds.json"), `{}`)
	env := map[string]string{"GEMINI_CLI_HOME": geminiHome}
	got := DetectHome(home, env)
	if len(got) != 1 || got[0].Provider != Gemini {
		t.Fatalf("DetectHome = %+v, want one gemini source", got)
	}
	if _, r := (&Prober{}).Identify(got[0]); r == nil || r.Cause != "api_shutdown" {
		t.Fatalf("identify = %+v, want unsupported/api_shutdown", r)
	}
}
