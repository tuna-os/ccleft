package main

import (
	"bytes"
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/json"
	"encoding/pem"
	"errors"
	"math/big"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"syscall"
	"testing"
	"time"

	"github.com/tuna-os/ccleft"
)

func mustWrite(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
}

func claudeHome(t *testing.T, acct string) string {
	home := t.TempDir()
	exp := time.Now().Add(time.Hour).UnixMilli()
	mustWrite(t, filepath.Join(home, ".claude", ".credentials.json"),
		`{"claudeAiOauth":{"accessToken":"tok-`+acct+`","refreshToken":"ref","expiresAt":`+jsonNum(exp)+`,"subscriptionType":"pro"}}`)
	mustWrite(t, filepath.Join(home, ".claude.json"), `{"oauthAccount":{"accountUuid":"`+acct+`","organizationUuid":"o"}}`)
	return home
}

func jsonNum(v int64) string { b, _ := json.Marshal(v); return string(b) }

func TestProbeJSONDedupesHomes(t *testing.T) {
	body, _ := os.ReadFile("../../testdata/claude_usage.json")
	var calls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		_, _ = w.Write(body)
	}))
	defer srv.Close()

	h1, h2 := claudeHome(t, "same"), claudeHome(t, "same")
	var out bytes.Buffer
	err := runProbe([]string{"--json", "--no-env", "--home", h1, "--home", h2, "--provider", "claude", "--endpoint", "claude=" + srv.URL}, &out)
	if err != nil {
		t.Fatal(err)
	}
	var o Output
	if err := json.Unmarshal(out.Bytes(), &o); err != nil {
		t.Fatalf("%v\n%s", err, out.String())
	}
	if len(o.Readings) != 1 || len(o.Readings[0].Homes) != 2 || o.Readings[0].State != ccleft.StateOK {
		t.Fatalf("readings: %+v", o.Readings)
	}
	if calls.Load() != 1 {
		t.Fatalf("upstream calls = %d", calls.Load())
	}
	if strings.Contains(out.String(), "tok-same") {
		t.Fatal("token leaked into output")
	}
}

func TestProbeTableAndConfigSources(t *testing.T) {
	body, _ := os.ReadFile("../../testdata/kiro_usage.json")
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer ksk_team2" {
			w.WriteHeader(400)
			_, _ = w.Write([]byte(`{"__type":"AccessDeniedException"}`))
			return
		}
		_, _ = w.Write(body)
	}))
	defer srv.Close()
	t.Setenv("CCLEFT_TEST_KIRO_TEAM2", "ksk_team2")
	cfg := filepath.Join(t.TempDir(), "ccleft.yaml")
	mustWrite(t, cfg, `
env_providers: false
sources:
  - provider: kiro
    label: team-2
    credentials_env: CCLEFT_TEST_KIRO_TEAM2
`)
	var out bytes.Buffer
	if err := runProbe([]string{"--config", cfg, "--endpoint", "kiro=" + srv.URL}, &out); err != nil {
		t.Fatal(err)
	}
	s := out.String()
	for _, want := range []string{"kiro", "ok", "KIRO POWER", "plan", "9710.78/10000 credits", "team-2"} {
		if !strings.Contains(s, want) {
			t.Fatalf("missing %q in:\n%s", want, s)
		}
	}

	// unknown config keys are rejected (typos must not silently drop homes)
	mustWrite(t, cfg, "homez: []\n")
	if err := runProbe([]string{"--config", cfg}, &out); err == nil {
		t.Fatal("unknown key accepted")
	}
}

func TestClientRejectsBadEndpoints(t *testing.T) {
	tests := []struct {
		name     string
		endpoint string
		want     string
	}{
		{
			name:     "unknown provider",
			endpoint: "cloude=http://127.0.0.1",
			want:     `unknown provider "cloude"`,
		},
		{
			name:     "missing separator",
			endpoint: "claude",
			want:     "expected provider=URL",
		},
		{
			name:     "empty URL",
			endpoint: "claude=",
			want:     "URL must not be empty",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			home := t.TempDir()
			var out bytes.Buffer
			err := runProbe([]string{"--no-env", "--home", home, "--endpoint", tt.endpoint}, &out)
			if err == nil || !strings.Contains(err.Error(), tt.want) {
				t.Fatalf("error = %v, want substring %q", err, tt.want)
			}
		})
	}
}

func TestClientRejectsWhitespaceEndpointURL(t *testing.T) {
	c := common{endpoints: multi{"claude= \t "}}
	if _, err := c.client(nil); err == nil || !strings.Contains(err.Error(), "URL must not be empty") {
		t.Fatalf("error = %v, want empty URL error", err)
	}
}

func TestClientRejectsUnknownMinInterval(t *testing.T) {
	cfg := filepath.Join(t.TempDir(), "ccleft.yaml")
	mustWrite(t, cfg, "min_interval:\n  cloude: 1m\n")
	var out bytes.Buffer
	err := runProbe([]string{"--no-env", "--config", cfg}, &out)
	if err == nil || !strings.Contains(err.Error(), `unknown provider "cloude"`) {
		t.Fatalf("error = %v, want unknown provider error", err)
	}
}

func TestRunServeRejectsInvalidClientConfig(t *testing.T) {
	tests := []struct {
		name     string
		endpoint string
		config   string
		refresh  string
		want     string
	}{
		{
			name:     "unknown endpoint provider",
			endpoint: "cloude=http://127.0.0.1",
			want:     `unknown provider "cloude"`,
		},
		{
			name:     "malformed endpoint",
			endpoint: "claude",
			want:     "expected provider=URL",
		},
		{
			name:   "unknown min_interval provider",
			config: "min_interval:\n  cloude: 1m\n",
			want:   `unknown provider "cloude"`,
		},
		{
			name:    "negative refresh",
			refresh: "-1s",
			want:    "--refresh must be positive",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			args := []string{"--no-env", "--home", t.TempDir(), "--addr", "invalid"}
			if tt.endpoint != "" {
				args = append(args, "--endpoint", tt.endpoint)
			}
			if tt.config != "" {
				cfg := filepath.Join(t.TempDir(), "ccleft.yaml")
				mustWrite(t, cfg, tt.config)
				args = append(args, "--config", cfg)
			}
			if tt.refresh != "" {
				args = append(args, "--refresh", tt.refresh)
			}
			err := runServe(args)
			if err == nil || !strings.Contains(err.Error(), tt.want) {
				t.Fatalf("error = %v, want substring %q", err, tt.want)
			}
		})
	}
}

func TestServeAddrDefault(t *testing.T) {
	if got := serveAddr("", nil); got != "127.0.0.1:9464" {
		t.Fatalf("default addr = %q, want loopback", got)
	}
	if got := serveAddr("", &Config{}); got != "127.0.0.1:9464" {
		t.Fatalf("empty config addr = %q, want loopback", got)
	}
	if got := serveAddr("", &Config{Addr: ":9464"}); got != ":9464" {
		t.Fatalf("config addr = %q", got)
	}
	if got := serveAddr(":9000", &Config{Addr: ":9464"}); got != ":9000" {
		t.Fatalf("flag addr = %q, want flag to win", got)
	}
}

func TestServeRoutes(t *testing.T) {
	s := &server{client: ccleft.NewClient(nil)}
	h := s.routes()
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest("GET", "/healthz", nil))
	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("healthz before refresh = %d", rec.Code)
	}
	rem := 40.0
	s.set(Output{GeneratedAt: time.Unix(1790000000, 0).UTC(), Readings: []ccleft.Reading{
		{Provider: ccleft.DeepSeek, Account: "abc", State: ccleft.StateOK, Windows: []ccleft.Window{{ID: "balance:usd", Kind: ccleft.KindBalance, Binding: true, Remaining: &rem, Unit: "usd"}}},
		{Provider: ccleft.Claude, Account: "def", State: ccleft.StateRateLimited, Windows: []ccleft.Window{}},
	}}, nil)

	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest("GET", "/readings?provider=deepseek", nil))
	var o Output
	if err := json.Unmarshal(rec.Body.Bytes(), &o); err != nil || len(o.Readings) != 1 || o.Readings[0].Provider != ccleft.DeepSeek {
		t.Fatalf("readings: %v %s", err, rec.Body.String())
	}
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest("GET", "/readings?provider=codex", nil))
	if !strings.Contains(rec.Body.String(), `"readings":[]`) {
		t.Fatalf("zero-match readings should be []: %s", rec.Body.String())
	}
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest("GET", "/metrics", nil))
	m := rec.Body.String()
	for _, want := range []string{
		`ccleft_remaining{provider="deepseek",account="abc",window="balance:usd",kind="balance",scope="",binding="true",unit="usd"} 40`,
		`ccleft_state{provider="claude",account="def",state="rate_limited"} 1`,
		`ccleft_last_refresh_timestamp_seconds 1790000000`,
		`# TYPE ccleft_upstream_requests_total counter`,
	} {
		if !strings.Contains(m, want) {
			t.Fatalf("missing %s in\n%s", want, m)
		}
	}
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest("GET", "/healthz", nil))
	if rec.Code != 200 {
		t.Fatalf("healthz = %d", rec.Code)
	}
}

func TestTLSFiles(t *testing.T) {
	if c, k, err := tlsFiles("", "", nil); err != nil || c != "" || k != "" {
		t.Fatalf("default: %q %q %v", c, k, err)
	}
	if c, k, err := tlsFiles("a", "b", &Config{TLSCert: "x", TLSKey: "y"}); err != nil || c != "a" || k != "b" {
		t.Fatalf("flags win: %q %q %v", c, k, err)
	}
	if c, k, err := tlsFiles("", "", &Config{TLSCert: "x", TLSKey: "y"}); err != nil || c != "x" || k != "y" {
		t.Fatalf("config: %q %q %v", c, k, err)
	}
	if _, _, err := tlsFiles("a", "", nil); err == nil {
		t.Fatal("cert without key must fail")
	}
	if _, _, err := tlsFiles("", "", &Config{TLSKey: "y"}); err == nil {
		t.Fatal("key without cert must fail")
	}
}

func freeAddr(t *testing.T) string {
	t.Helper()
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	return l.Addr().String()
}

// startServe runs the server offline against an empty home. The returned stop
// cancels its context and fails the test unless it then returns nil.
func startServe(t *testing.T, args ...string) (stop func()) {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	done := make(chan error, 1)
	args = append([]string{"--no-env", "--home", t.TempDir()}, args...)
	go func() { done <- runServeContext(ctx, args) }()
	return func() {
		t.Helper()
		cancel()
		select {
		case err := <-done:
			if err != nil {
				t.Fatalf("serve returned %v, want nil", err)
			}
		case <-time.After(10 * time.Second):
			t.Fatal("serve did not shut down")
		}
	}
}

// waitReadings polls /readings until it holds a refresh other than after.
func waitReadings(t *testing.T, hc *http.Client, base string, after time.Time) time.Time {
	t.Helper()
	var last error
	for deadline := time.Now().Add(10 * time.Second); time.Now().Before(deadline); time.Sleep(10 * time.Millisecond) {
		res, err := hc.Get(base + "/readings")
		if err != nil {
			last = err
			continue
		}
		var o Output
		last = json.NewDecoder(res.Body).Decode(&o)
		res.Body.Close()
		if last == nil && !o.GeneratedAt.IsZero() && !o.GeneratedAt.Equal(after) {
			return o.GeneratedAt
		}
	}
	t.Fatalf("no new refresh from %s; last error: %v", base, last)
	return time.Time{}
}

func TestRunServeRefreshesAndShutsDown(t *testing.T) {
	addr := freeAddr(t)
	stop := startServe(t, "--addr", addr, "--refresh", "20ms")
	hc := &http.Client{Timeout: time.Second}
	first := waitReadings(t, hc, "http://"+addr, time.Time{})
	waitReadings(t, hc, "http://"+addr, first) // the ticker refreshed again
	stop()
	if res, err := hc.Get("http://" + addr + "/healthz"); err == nil {
		res.Body.Close()
		t.Fatal("still listening after shutdown")
	}
}

// selfSigned writes a throwaway certificate for 127.0.0.1 and its key.
func selfSigned(t *testing.T) (certFile, keyFile string, pool *x509.CertPool) {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	tmpl := &x509.Certificate{
		SerialNumber: big.NewInt(1),
		Subject:      pkix.Name{CommonName: "ccleft-test"},
		NotBefore:    time.Now().Add(-time.Hour),
		NotAfter:     time.Now().Add(time.Hour),
		IPAddresses:  []net.IP{net.ParseIP("127.0.0.1")},
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	keyDER, err := x509.MarshalECPrivateKey(key)
	if err != nil {
		t.Fatal(err)
	}
	certPEM := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der})
	dir := t.TempDir()
	certFile, keyFile = filepath.Join(dir, "cert.pem"), filepath.Join(dir, "key.pem")
	mustWrite(t, certFile, string(certPEM))
	mustWrite(t, keyFile, string(pem.EncodeToMemory(&pem.Block{Type: "EC PRIVATE KEY", Bytes: keyDER})))
	pool = x509.NewCertPool()
	pool.AppendCertsFromPEM(certPEM)
	return certFile, keyFile, pool
}

func TestRunServeTLS(t *testing.T) {
	certFile, keyFile, pool := selfSigned(t)
	addr := freeAddr(t)
	stop := startServe(t, "--addr", addr, "--tls-cert", certFile, "--tls-key", keyFile)
	tr := &http.Transport{TLSClientConfig: &tls.Config{RootCAs: pool}}
	defer tr.CloseIdleConnections()
	waitReadings(t, &http.Client{Timeout: time.Second, Transport: tr}, "https://"+addr, time.Time{})
	stop()
}

func TestRunServeReturnsListenError(t *testing.T) {
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	err = runServe([]string{"--no-env", "--home", t.TempDir(), "--addr", l.Addr().String()})
	if !errors.Is(err, syscall.EADDRINUSE) {
		t.Fatalf("error = %v, want address in use", err)
	}
}

func TestCommandsRejectPositionalArguments(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	// A cancelled context makes serve return at once if it gets as far as listening.
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	args := []string{"--no-env", "extra", "--json"}
	for name, run := range map[string]func() error{
		"probe": func() error { return runProbe(args, &bytes.Buffer{}) },
		"serve": func() error { return runServeContext(ctx, args) },
	} {
		if err := run(); err == nil || !strings.Contains(err.Error(), `"extra"`) {
			t.Errorf("%s: err = %v, want it to name the unexpected argument", name, err)
		}
	}
}

func TestCommandsTreatHelpAsSuccess(t *testing.T) {
	if err := runProbe([]string{"--help"}, &bytes.Buffer{}); err != nil {
		t.Errorf("probe --help: %v", err)
	}
	if err := runServeContext(context.Background(), []string{"--help"}); err != nil {
		t.Errorf("serve --help: %v", err)
	}
}
