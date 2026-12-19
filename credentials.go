package ccleft

import "sort"

// credentialSpec is the one place a provider declares where its credentials
// live. DetectHome, DetectEnv and the CLI's environment forwarding are all
// derived from it, so a new location is added next to the provider's identify
// and nowhere else.
type credentialSpec struct {
	// order fixes the detection order (Claude, Codex, Agy, Gemini, Kiro,
	// DeepSeek, Muse, Copilot, OpenCode).
	order int
	// keys are the credential environment variables identify reads.
	keys []string
	// dirs are the directory environment variables identify honours; they are
	// meaningful only for the process's own home.
	dirs []string
	// envOnly marks providers with no home-based credential: they are added
	// once per process, not once per home.
	envOnly bool
	// envDetect lists the keys whose presence makes DetectEnv create a source.
	envDetect []string
	// detect reports whether credential files exist for src (DetectHome).
	detect func(src Source) bool
}

var credentialSpecs = map[Provider]credentialSpec{}

func sortedSpecs() []Provider {
	ps := make([]Provider, 0, len(credentialSpecs))
	for p := range credentialSpecs {
		ps = append(ps, p)
	}
	sort.Slice(ps, func(i, j int) bool { return credentialSpecs[ps[i]].order < credentialSpecs[ps[j]].order })
	return ps
}

// ProviderEnvKeys returns the environment variables a built-in provider reads:
// credential holds API keys and tokens, directory holds variables that move
// its credential directory. Unknown providers return nil slices.
func ProviderEnvKeys(p Provider) (credential, directory []string) {
	s, ok := credentialSpecs[p]
	if !ok {
		return nil, nil
	}
	return append([]string(nil), s.keys...), append([]string(nil), s.dirs...)
}

// ProviderEnvOnly reports whether a built-in provider is configured only
// through the process environment, with no per-home credential files.
func ProviderEnvOnly(p Provider) bool { return credentialSpecs[p].envOnly }

// geminiOAuthPath is where Gemini CLI keeps its OAuth credential:
// $GEMINI_CLI_HOME/.gemini/oauth_creds.json, else under the source home.
func geminiOAuthPath(src Source) string {
	if d := src.env("GEMINI_CLI_HOME"); d != "" {
		return d + "/.gemini/oauth_creds.json"
	}
	return src.path(".gemini", "oauth_creds.json")
}
