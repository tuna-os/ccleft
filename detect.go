package ccleft

import (
	"os/exec"
)

// detectOrder is the order DetectHome and DetectEnv report providers in.
// Every built-in provider appears once (TestDetectOrderCoversProviders).
var detectOrder = []Provider{Claude, Codex, Agy, Gemini, Kiro, DeepSeek, Muse, Copilot}

// DetectHome returns a Source for every provider whose credentials are
// present under home (files only; no network, nothing executed). env
// carries per-home overrides such as CODEX_HOME / CLAUDE_CONFIG_DIR /
// GEMINI_CLI_HOME. Each provider's own credential declaration says which
// files to look for.
func DetectHome(home string, env map[string]string) []Source {
	base := Source{Home: home, Env: env}
	var out []Source
	for _, p := range detectOrder {
		c, ok := builtinCredentials(p)
		if !ok || c.homeFiles == nil {
			continue
		}
		for _, f := range c.homeFiles(base) {
			if fileExists(f) {
				s := base
				s.Provider = p
				out = append(out, s)
				break
			}
		}
	}
	return out
}

// DetectEnv returns a Source for every API-key provider whose key is set in
// env (KIRO_API_KEY, DEEPSEEK_API_KEY, META_API_KEY / MUSE_API_KEY,
// COPILOT_GITHUB_TOKEN). GH_TOKEN and GITHUB_TOKEN do not add a Copilot
// source on their own: other tools set them too. Copilot still reads them
// from a source's Env once the source exists.
func DetectEnv(env map[string]string) []Source {
	var out []Source
	for _, p := range detectOrder {
		c, ok := builtinCredentials(p)
		if !ok {
			continue
		}
		for _, k := range c.detectEnv {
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
