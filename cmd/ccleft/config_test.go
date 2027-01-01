package main

import (
	"context"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/tuna-os/ccleft"
)

func resetSourcePlanningEnv(t *testing.T, home string) {
	t.Helper()
	t.Setenv("HOME", home)
	t.Setenv("PATH", "/synthetic/bin")
	for _, key := range append(append([]string{}, envKeys...), homeEnvKeys...) {
		t.Setenv(key, "")
	}
}

func TestBuildSourcesHomes(t *testing.T) {
	root := t.TempDir()
	selfHome := filepath.Join(root, "self")
	resetSourcePlanningEnv(t, selfHome)
	t.Setenv("CODEX_HOME", "/process/codex")
	t.Setenv("CLAUDE_CONFIG_DIR", "/process/claude")
	t.Setenv("COPILOT_GITHUB_TOKEN", "synthetic-copilot-token")
	t.Setenv("KIRO_API_KEY", "synthetic-kiro-key")

	got, err := buildSources(plan{
		homes: []HomeConfig{
			{
				Path:      "~/workspace",
				Label:     "expanded",
				Providers: []string{"claude"},
				Env: map[string]string{
					"CLAUDE_CONFIG_DIR": "/home-specific/claude",
					"CUSTOM_SETTING":    "custom-value",
				},
			},
			{
				Path:      selfHome,
				Label:     "self",
				Providers: []string{"claude", "kiro", "deepseek", "muse", "copilot"},
				Env: map[string]string{
					"CODEX_HOME": "/home-specific/codex",
				},
			},
		},
		envProviders: false,
	})
	if err != nil {
		t.Fatal(err)
	}

	want := []ccleft.Source{
		{
			Provider: ccleft.Claude,
			Home:     filepath.Join(selfHome, "workspace"),
			Label:    "expanded",
			Agent:    "expanded",
			Env: map[string]string{
				"PATH":              "/synthetic/bin",
				"CLAUDE_CONFIG_DIR": "/home-specific/claude",
				"CUSTOM_SETTING":    "custom-value",
			},
		},
		{
			Provider: ccleft.Claude,
			Home:     selfHome,
			Label:    "self",
			Agent:    "self",
			Env: map[string]string{
				"PATH":              "/synthetic/bin",
				"CODEX_HOME":        "/home-specific/codex",
				"CLAUDE_CONFIG_DIR": "/process/claude",
			},
		},
		{
			Provider: ccleft.Muse,
			Home:     selfHome,
			Label:    "self",
			Agent:    "self",
			Env: map[string]string{
				"PATH":                 "/synthetic/bin",
				"CODEX_HOME":           "/home-specific/codex",
				"CLAUDE_CONFIG_DIR":    "/process/claude",
				"COPILOT_GITHUB_TOKEN": "synthetic-copilot-token",
				"KIRO_API_KEY":         "synthetic-kiro-key",
			},
		},
		{
			Provider: ccleft.Copilot,
			Home:     selfHome,
			Label:    "self",
			Agent:    "self",
			Env: map[string]string{
				"PATH":                 "/synthetic/bin",
				"CODEX_HOME":           "/home-specific/codex",
				"CLAUDE_CONFIG_DIR":    "/process/claude",
				"COPILOT_GITHUB_TOKEN": "synthetic-copilot-token",
				"KIRO_API_KEY":         "synthetic-kiro-key",
			},
		},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("sources mismatch\n got: %#v\nwant: %#v", got, want)
	}
}

func TestBuildSourcesHomeProvidersIntersectFilter(t *testing.T) {
	home := t.TempDir()
	resetSourcePlanningEnv(t, t.TempDir())
	// Credentials auto-detection would find, to catch a fall-through to it.
	auth := filepath.Join(home, ".codex", "auth.json")
	if err := os.MkdirAll(filepath.Dir(auth), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(auth, []byte("{}"), 0o600); err != nil {
		t.Fatal(err)
	}
	if len(ccleft.DetectHome(home, nil)) == 0 {
		t.Fatal("fixture home is not auto-detected")
	}

	for _, tc := range []struct {
		name   string
		filter []ccleft.Provider
		want   []ccleft.Provider
	}{
		{name: "overlap", filter: []ccleft.Provider{ccleft.Codex}, want: []ccleft.Provider{ccleft.Codex}},
		{name: "disjoint", filter: []ccleft.Provider{ccleft.Kiro}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, err := buildSources(plan{
				homes:     []HomeConfig{{Path: home, Providers: []string{"claude", "codex"}}},
				providers: tc.filter,
			})
			if err != nil {
				t.Fatal(err)
			}
			var providers []ccleft.Provider
			for _, s := range got {
				providers = append(providers, s.Provider)
			}
			if !reflect.DeepEqual(providers, tc.want) {
				t.Fatalf("providers = %v, want %v", providers, tc.want)
			}
		})
	}
}

func TestBuildSourcesEnvProviders(t *testing.T) {
	t.Run("disabled", func(t *testing.T) {
		resetSourcePlanningEnv(t, t.TempDir())
		t.Setenv("KIRO_API_KEY", "synthetic-kiro-key")

		got, err := buildSources(plan{envProviders: false})
		if err != nil {
			t.Fatal(err)
		}
		if got != nil {
			t.Fatalf("sources = %#v, want nil", got)
		}
	})

	t.Run("enabled", func(t *testing.T) {
		resetSourcePlanningEnv(t, t.TempDir())
		t.Setenv("KIRO_API_KEY", "synthetic-kiro-key")
		t.Setenv("DEEPSEEK_API_KEY", "synthetic-deepseek-key")
		t.Setenv("META_API_KEY", "synthetic-meta-key")
		t.Setenv("MUSE_API_KEY", "synthetic-muse-key")
		t.Setenv("COPILOT_GITHUB_TOKEN", "synthetic-copilot-token")

		env := map[string]string{
			"KIRO_API_KEY":         "synthetic-kiro-key",
			"DEEPSEEK_API_KEY":     "synthetic-deepseek-key",
			"META_API_KEY":         "synthetic-meta-key",
			"MUSE_API_KEY":         "synthetic-muse-key",
			"COPILOT_GITHUB_TOKEN": "synthetic-copilot-token",
		}
		want := []ccleft.Source{
			{Provider: ccleft.Kiro, Env: env},
			{Provider: ccleft.DeepSeek, Env: env},
			{Provider: ccleft.Muse, Env: env},
			{Provider: ccleft.Copilot, Env: env},
		}
		got, err := buildSources(plan{envProviders: true})
		if err != nil {
			t.Fatal(err)
		}
		if !reflect.DeepEqual(got, want) {
			t.Fatalf("sources mismatch\n got: %#v\nwant: %#v", got, want)
		}
	})

	t.Run("explicit filter", func(t *testing.T) {
		resetSourcePlanningEnv(t, t.TempDir())
		t.Setenv("KIRO_API_KEY", "synthetic-kiro-key")
		t.Setenv("DEEPSEEK_API_KEY", "synthetic-deepseek-key")
		env := map[string]string{
			"KIRO_API_KEY":     "synthetic-kiro-key",
			"DEEPSEEK_API_KEY": "synthetic-deepseek-key",
		}

		got, err := buildSources(plan{
			providers:    []ccleft.Provider{ccleft.Claude, ccleft.DeepSeek},
			envProviders: true,
		})
		if err != nil {
			t.Fatal(err)
		}
		want := []ccleft.Source{{Provider: ccleft.DeepSeek, Env: env}}
		if !reflect.DeepEqual(got, want) {
			t.Fatalf("sources mismatch\n got: %#v\nwant: %#v", got, want)
		}
	})
}

func TestBuildSourcesExtraCredentials(t *testing.T) {
	root := t.TempDir()
	resetSourcePlanningEnv(t, filepath.Join(root, "home"))
	t.Setenv("CCLEFT_TEST_SOURCE_SECRET", "  synthetic-env-secret  ")
	credentialsFile := filepath.Join(root, "credentials")
	if err := os.WriteFile(credentialsFile, []byte("\n synthetic-file-secret \n"), 0o600); err != nil {
		t.Fatal(err)
	}

	got, err := buildSources(plan{extra: []SourceConf{
		{
			Provider:       "kiro",
			Home:           "/synthetic/env-home",
			Label:          "env-credentials",
			Env:            map[string]string{"PATH": "/source/bin", "CUSTOM_SETTING": "custom-value"},
			CredentialsEnv: "CCLEFT_TEST_SOURCE_SECRET",
		},
		{
			Provider:        "deepseek",
			Home:            "/synthetic/file-home",
			Label:           "file-credentials",
			CredentialsFile: credentialsFile,
		},
	}})
	if err != nil {
		t.Fatal(err)
	}
	want := []ccleft.Source{
		{
			Provider:    ccleft.Kiro,
			Home:        "/synthetic/env-home",
			Label:       "env-credentials",
			Agent:       "env-credentials",
			Env:         map[string]string{"PATH": "/source/bin", "CUSTOM_SETTING": "custom-value"},
			Credentials: "synthetic-env-secret",
		},
		{
			Provider:    ccleft.DeepSeek,
			Home:        "/synthetic/file-home",
			Label:       "file-credentials",
			Agent:       "file-credentials",
			Env:         map[string]string{"PATH": "/synthetic/bin"},
			Credentials: "synthetic-file-secret",
		},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("sources mismatch\n got: %#v\nwant: %#v", got, want)
	}
}

func TestBuildSourcesCredentialErrors(t *testing.T) {
	t.Run("empty environment variable", func(t *testing.T) {
		resetSourcePlanningEnv(t, t.TempDir())
		t.Setenv("CCLEFT_TEST_EMPTY_SECRET", "  ")
		_, err := buildSources(plan{extra: []SourceConf{{
			Provider:       "kiro",
			Label:          "team-env",
			CredentialsEnv: "CCLEFT_TEST_EMPTY_SECRET",
		}}})
		if err == nil || !strings.Contains(err.Error(), "source kiro/team-env: env CCLEFT_TEST_EMPTY_SECRET is empty") {
			t.Fatalf("error = %v", err)
		}
	})

	for _, tt := range []struct{ name, content string }{
		{"empty credentials file", ""},
		{"whitespace-only credentials file", " \n\t\n"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			root := t.TempDir()
			resetSourcePlanningEnv(t, filepath.Join(root, "home"))
			file := filepath.Join(root, "credentials")
			if err := os.WriteFile(file, []byte(tt.content), 0o600); err != nil {
				t.Fatal(err)
			}
			_, err := buildSources(plan{extra: []SourceConf{{
				Provider:        "claude",
				Label:           "team-file",
				CredentialsFile: file,
			}}})
			want := "source claude/team-file: file " + file + " is empty"
			if err == nil || !strings.Contains(err.Error(), want) {
				t.Fatalf("error = %v, want %q", err, want)
			}
		})
	}

	t.Run("missing credentials file", func(t *testing.T) {
		root := t.TempDir()
		resetSourcePlanningEnv(t, filepath.Join(root, "home"))
		missing := filepath.Join(root, "missing-credentials")
		_, err := buildSources(plan{extra: []SourceConf{{
			Provider:        "deepseek",
			Label:           "team-file",
			CredentialsFile: missing,
		}}})
		if err == nil {
			t.Fatal("missing credentials file accepted")
		}
		for _, want := range []string{"source deepseek/team-file:", missing} {
			if !strings.Contains(err.Error(), want) {
				t.Fatalf("error = %q, want substring %q", err, want)
			}
		}
	})
}

func TestBuildSourcesRejectsInvalidProviders(t *testing.T) {
	tests := []struct {
		name string
		plan plan
	}{
		{
			name: "home",
			plan: plan{homes: []HomeConfig{{
				Path:      "/synthetic/home",
				Providers: []string{"not-a-provider"},
			}}},
		},
		{
			name: "extra source",
			plan: plan{extra: []SourceConf{{
				Provider: "not-a-provider",
			}}},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			resetSourcePlanningEnv(t, t.TempDir())
			_, err := buildSources(tt.plan)
			if err == nil || !strings.Contains(err.Error(), `ccleft: unknown provider "not-a-provider"`) {
				t.Fatalf("error = %v", err)
			}
		})
	}
}

func TestBuildSourcesAutoDetectsGeminiAPIKey(t *testing.T) {
	for _, k := range []string{"GEMINI_API_KEY", "GOOGLE_API_KEY"} {
		t.Run(k, func(t *testing.T) {
			home := t.TempDir()
			resetSourcePlanningEnv(t, home)
			t.Setenv(k, "synthetic-gemini-key")

			srcs, err := buildSources(plan{homes: []HomeConfig{{Path: home}}, envProviders: true})
			if err != nil {
				t.Fatal(err)
			}
			if len(srcs) != 1 || srcs[0].Provider != ccleft.Gemini {
				t.Fatalf("sources = %#v, want the gemini source", srcs)
			}
			if r := (&ccleft.Prober{}).Probe(context.Background(), srcs[0]); r.Cause != "api_key_login" {
				t.Fatalf("probe = %s/%s, want unsupported/api_key_login", r.State, r.Cause)
			}
		})
	}
}

// Every credential env key a provider declares must reach a probe that does
// not report no_credentials, however the CLI builds the source.
func TestBuildSourcesDeclaredEnvKeysReachProbe(t *testing.T) {
	for _, p := range ccleft.RegisteredProviders() {
		creds, _ := ccleft.ProviderEnvKeys(p)
		for _, k := range creds {
			t.Run(string(p)+"/"+k, func(t *testing.T) {
				for _, e := range envKeys {
					t.Setenv(e, "")
				}
				t.Setenv(k, "x")
				home := t.TempDir()
				srcs, err := buildSources(plan{
					homes:        []HomeConfig{{Path: home}},
					providers:    []ccleft.Provider{p},
					envProviders: true,
				})
				if err != nil {
					t.Fatal(err)
				}
				if len(srcs) == 0 {
					t.Fatalf("no source built for %s", p)
				}
				for _, s := range srcs {
					r := (&ccleft.Prober{}).Probe(context.Background(), s)
					if r.Cause == "no_credentials" {
						t.Fatalf("%s=x still reports no_credentials: %+v", k, r)
					}
				}
			})
		}
	}
}

func TestBuildSourcesHomeEnvKeysComeFromProviders(t *testing.T) {
	for _, k := range []string{"GEMINI_CLI_HOME", "CODEX_HOME", "CLAUDE_CONFIG_DIR", "XDG_CONFIG_HOME", "GH_CONFIG_DIR"} {
		found := false
		for _, h := range homeEnvKeys {
			found = found || h == k
		}
		if !found {
			t.Errorf("homeEnvKeys is missing %s", k)
		}
	}
	for _, k := range []string{"GEMINI_API_KEY", "GOOGLE_API_KEY", "GH_TOKEN", "KIRO_API_KEY"} {
		found := false
		for _, h := range envKeys {
			found = found || h == k
		}
		if !found {
			t.Errorf("envKeys is missing %s", k)
		}
	}
}

func FuzzLoadConfig(f *testing.F) {
	if b, err := os.ReadFile(filepath.Join("..", "..", "ccleft.example.yaml")); err == nil {
		f.Add(b)
	}
	f.Add([]byte("sources: []\n"))
	f.Add([]byte("{{{"))
	f.Add([]byte(""))
	f.Fuzz(func(t *testing.T, data []byte) {
		path := filepath.Join(t.TempDir(), "config.yaml")
		if err := os.WriteFile(path, data, 0o600); err != nil {
			t.Fatal(err)
		}
		_, _ = loadConfig(path)
	})
}

func TestLoadConfigRejectsAdditionalDocuments(t *testing.T) {
	const multiple = "multiple YAML documents"
	for _, tc := range []struct {
		name, body, wantErr string
	}{
		{name: "single document", body: "env_providers: false\n"},
		{name: "explicit document markers", body: "---\nenv_providers: false\n...\n# trailing comment\n"},
		{name: "second document with unknown key", body: "env_providers: false\n---\nhomez: []\n", wantErr: multiple},
		{name: "second document with valid key", body: "env_providers: false\n---\nrefresh: 5m\n", wantErr: multiple},
		{name: "malformed second document", body: "env_providers: false\n---\nhomes: [\n", wantErr: "yaml:"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "ccleft.yaml")
			if err := os.WriteFile(path, []byte(tc.body), 0o600); err != nil {
				t.Fatal(err)
			}
			c, err := loadConfig(path)
			if tc.wantErr == "" {
				if err != nil {
					t.Fatal(err)
				}
				if c.EnvProviders == nil || *c.EnvProviders {
					t.Fatalf("env_providers = %v, want false", c.EnvProviders)
				}
				return
			}
			if err == nil || !strings.Contains(err.Error(), tc.wantErr) || !strings.Contains(err.Error(), path) {
				t.Fatalf("error = %v, want %q naming %s", err, tc.wantErr, path)
			}
		})
	}
}
