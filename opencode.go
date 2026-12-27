package ccleft

import (
	"errors"
	"path/filepath"
)

// opencode (sst/opencode): the CLI routes to whatever providers the user
// configured, and neither it nor its free Zen tier exposes a remaining-quota
// endpoint. ccleft therefore reports a static "unsupported" verdict (cause
// "unmetered") so the lane is visible in /readings instead of missing. It
// reads no credential contents and makes no network call.

func init() {
	register(OpenCode, impl{identify: opencodeIdentify, fetch: unreachableFetch, cred: credentialSpec{
		order:  9,
		dirs:   []string{"XDG_DATA_HOME", "XDG_CONFIG_HOME"},
		detect: opencodeDetect,
	}})
}

// opencodePaths lists the files whose presence shows opencode is set up:
// auth.json under the data dir and opencode.json(c) under the config dir.
func opencodePaths(src Source) []string {
	data, cfg := src.path(".local", "share"), src.path(".config")
	if d := src.env("XDG_DATA_HOME"); d != "" {
		data = d
	}
	if d := src.env("XDG_CONFIG_HOME"); d != "" {
		cfg = d
	}
	if data == "" && cfg == "" {
		return nil
	}
	var paths []string
	if data != "" {
		paths = append(paths, filepath.Join(data, "opencode", "auth.json"))
	}
	if cfg != "" {
		paths = append(paths,
			filepath.Join(cfg, "opencode", "opencode.json"),
			filepath.Join(cfg, "opencode", "opencode.jsonc"),
		)
	}
	return paths
}

func opencodeDetect(src Source) bool {
	for _, p := range opencodePaths(src) {
		if fileExists(p) {
			return true
		}
	}
	return false
}

func opencodeIdentify(p *Prober, src Source) (credential, *Reading) {
	found := ""
	for _, path := range opencodePaths(src) {
		if fileExists(path) {
			found = path
			break
		}
	}
	if found == "" {
		r := fail(OpenCode, StateAuthRequired, "no_credentials", errors.New("no opencode auth.json or opencode.json found"))
		return credential{}, &r
	}
	c := credential{account: fingerprint(OpenCode, "home:"+filepath.Dir(found))}
	r := fail(OpenCode, StateUnsupported, "unmetered", errors.New("opencode (including its free Zen models) exposes no remaining-quota source; reported as present but unmetered"))
	return c, &r
}
