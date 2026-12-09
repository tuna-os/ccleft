package ccleft

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"syscall"
)

// Source names one credential to probe.
//
// Every filesystem path is derived from Home (or an Env override such as
// CODEX_HOME or CLAUDE_CONFIG_DIR); the process's own $HOME and environment
// are never consulted, so one ccleft process can serve many agent homes.
type Source struct {
	Provider Provider `json:"provider" yaml:"provider"`
	// Home is the agent's home directory (where .claude/, .codex/, ... live).
	Home string `json:"home,omitempty" yaml:"home,omitempty"`
	// Env holds provider-relevant variables (CODEX_HOME, CLAUDE_CONFIG_DIR,
	// KIRO_API_KEY, DEEPSEEK_API_KEY, GH_TOKEN, ...). It is NOT the process
	// environment unless the caller copies it in.
	Env map[string]string `json:"-" yaml:"env,omitempty"`
	// Credentials, when set, overrides credential discovery: an access token
	// (Claude, Codex), API key (Kiro, DeepSeek) or GitHub token (Copilot).
	Credentials string `json:"-" yaml:"-"`
	// Label is a free-form display name (optional).
	Label string `json:"label,omitempty" yaml:"label,omitempty"`
}

func (s Source) env(k string) string {
	if s.Env == nil {
		return ""
	}
	return strings.TrimSpace(s.Env[k])
}

// firstEnv returns the first of keys set in src.Env.
func (s Source) firstEnv(keys []string) string {
	for _, k := range keys {
		if v := s.env(k); v != "" {
			return v
		}
	}
	return ""
}

// path joins elements under Home; empty when Home is unset.
func (s Source) path(elem ...string) string {
	if s.Home == "" {
		return ""
	}
	return filepath.Join(append([]string{s.Home}, elem...)...)
}

// fingerprint derives the non-secret account key: 16 hex chars of
// sha256("ccleft\x00<provider>\x00<identity>"). The identity may be a secret
// (an API key); the truncated, domain-separated hash is not reversible.
func fingerprint(p Provider, identity string) string {
	sum := sha256.Sum256([]byte("ccleft\x00" + string(p) + "\x00" + identity))
	return hex.EncodeToString(sum[:])[:16]
}

func readJSON(path string, v any) error {
	return readJSONMax(path, maxCredentialFile, v)
}

func readJSONMax(path string, max int64, v any) error {
	b, err := readFileMax(path, max)
	if err != nil {
		return err
	}
	return json.Unmarshal(b, v)
}

func fileExists(p string) bool {
	if p == "" {
		return false
	}
	st, err := os.Stat(p)
	return err == nil && !st.IsDir()
}

// maxCredentialFile is the most readFile takes from one file. Token files are
// a few kilobytes. The limit is on the bytes read, but what it protects is the
// memory the parser needs: decoding into a map, or any YAML, takes 40 to 70
// times the size of a file made of many small values, so a larger limit lets
// one home use gigabytes.
const maxCredentialFile = 1 << 20

// maxStateFile is the limit for .claude.json, which also carries per-project
// state and reaches megabytes. It is only ever decoded into a struct of known
// fields, which takes no more memory than the file.
const maxStateFile = 32 << 20

// readFile reads a credential file from an agent home. The home is written by
// the agent, not by ccleft, so the file is untrusted: a FIFO there would block
// the open for ever, and a device or a huge file would be read until memory
// runs out. Either would stop every other account's probe with it, so only a
// regular file of at most maxCredentialFile bytes is read.
func readFile(path string) ([]byte, error) {
	return readFileMax(path, maxCredentialFile)
}

func readFileMax(path string, max int64) ([]byte, error) {
	// O_NONBLOCK makes opening a FIFO return at once; it does not change how
	// a regular file is read.
	f, err := os.OpenFile(path, os.O_RDONLY|syscall.O_NONBLOCK, 0)
	if err != nil {
		return nil, err
	}
	defer func() { _ = f.Close() }()
	// Checked on the open descriptor, so the file cannot be swapped between
	// the check and the read.
	st, err := f.Stat()
	if err != nil {
		return nil, err
	}
	if !st.Mode().IsRegular() {
		return nil, fmt.Errorf("%s: not a regular file", path)
	}
	if st.Size() > max {
		return nil, fmt.Errorf("%s: larger than %d bytes", path, max)
	}
	// The limit also covers a file that grows after the size check.
	b, err := io.ReadAll(io.LimitReader(f, max+1))
	if err != nil {
		return nil, err
	}
	if int64(len(b)) > max {
		return nil, fmt.Errorf("%s: larger than %d bytes", path, max)
	}
	return b, nil
}
