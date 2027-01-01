package ccleft

import (
	"os/exec"
)

// DetectHome returns a Source for every provider whose credentials are
// present under home (files only; no network, nothing executed). env
// carries per-home overrides such as CODEX_HOME / CLAUDE_CONFIG_DIR. Each
// provider declares its own credential location (see credentials.go).
func DetectHome(home string, env map[string]string) []Source {
	base := Source{Home: home, Env: env}
	var out []Source
	for _, p := range sortedSpecs() {
		if d := credentialSpecs[p].detect; d != nil && d(base) {
			s := base
			s.Provider = p
			out = append(out, s)
		}
	}
	return out
}

// DetectEnv returns a Source for every API-key provider whose key is set in
// env: GEMINI_API_KEY / GOOGLE_API_KEY, KIRO_API_KEY, DEEPSEEK_API_KEY,
// META_API_KEY / MUSE_API_KEY and COPILOT_GITHUB_TOKEN. GH_TOKEN and GITHUB_TOKEN do not create a Copilot
// source on their own; they only authenticate one that already exists.
func DetectEnv(env map[string]string) []Source {
	var out []Source
	for _, p := range sortedSpecs() {
		for _, k := range credentialSpecs[p].envDetect {
			if env[k] != "" {
				out = append(out, Source{Provider: p, Env: env})
				break
			}
		}
	}
	return out
}

// AgyAvailable reports whether an agy binary can be found (Detect skips
// nothing on this basis; agy sources without the binary report
// cause not_installed).
func AgyAvailable(path string) bool {
	if path == "" {
		path = "agy"
	}
	_, err := exec.LookPath(path)
	return err == nil
}
