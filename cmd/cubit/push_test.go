package main

import (
	"bytes"
	"context"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/Hedronite/cubit/internal/config"
	"github.com/Hedronite/cubit/internal/push"
	"github.com/Hedronite/cubit/internal/scan"
	"github.com/Hedronite/cubit/internal/serve"
	"github.com/Hedronite/cubit/internal/version"
)

const cliToken = "cli-token-from-file"

func writeToken(t *testing.T, mode os.FileMode) string {
	t.Helper()
	p := filepath.Join(t.TempDir(), "token")
	if err := os.WriteFile(p, []byte(cliToken+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(p, mode); err != nil {
		t.Fatal(err)
	}
	return p
}

// pushRecorder is one testimony endpoint: it counts requests and remembers the
// last body and authorization header.
type pushRecorder struct {
	mu   sync.Mutex
	hits int
	body []byte
	auth string
	path string
	// atPush runs inside the handler, so a test can look at the filesystem at
	// the moment the push arrives.
	atPush func()
}

func (r *pushRecorder) record(w http.ResponseWriter, req *http.Request) {
	r.mu.Lock()
	r.hits++
	r.auth = req.Header.Get("Authorization")
	r.path = req.URL.Path
	r.body, _ = io.ReadAll(req.Body)
	hook := r.atPush
	r.mu.Unlock()
	if hook != nil {
		hook()
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusAccepted)
	_, _ = io.WriteString(w, `{"apiVersion":"vigil.receipt/v0","source":"cubit","generated_at":"2026-01-15T12:00:00Z","received_at":"2026-01-15T12:00:01Z"}`)
}

func (r *pushRecorder) state() (int, []byte, string, string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.hits, r.body, r.auth, r.path
}

func pushServer(t *testing.T, r *pushRecorder) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(r.record))
	t.Cleanup(srv.Close)
	return srv
}

// The push arrives after every other output is written, and the bytes are the
// ones --json printed.
func TestScanPushSendsTheSameBytesLast(t *testing.T) {
	cfg, _ := tfConfig(t)
	tfdir := t.TempDir()
	rec := &pushRecorder{}
	rec.atPush = func() {
		if _, err := os.Stat(filepath.Join(tfdir, "cubit.prom")); err != nil {
			t.Errorf("the push arrived before cubit.prom was written: %v", err)
		}
	}
	srv := pushServer(t, rec)

	code, out, errOut := exec(t, "scan", "--json", "--config", cfg,
		"--textfile-dir", tfdir, "--push", srv.URL, "--token-file", writeToken(t, 0o600))
	if code != 1 || out == "" {
		t.Fatalf("exit %d, stdout %q, stderr %q", code, out, errOut)
	}
	hits, body, auth, path := rec.state()
	if hits != 1 {
		t.Fatalf("%d pushes, want exactly 1", hits)
	}
	if string(body) != out {
		t.Errorf("the pushed bytes differ from --json on stdout:\n--- stdout\n%s\n--- body\n%s", out, body)
	}
	if auth != "Bearer "+cliToken {
		t.Errorf("Authorization = %q", auth)
	}
	if path != push.Route {
		t.Errorf("path %q, want %q", path, push.Route)
	}
	if strings.Contains(errOut, "push failed") {
		t.Errorf("a working push reported a failure: %q", errOut)
	}
}

// A refused document is exit 8 after the document is printed, and the token
// never reaches stderr.
func TestScanPushFailureIsExit8AndLeaksNothing(t *testing.T) {
	cfg, _ := tfConfig(t)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusConflict)
		_, _ = io.WriteString(w, `{"apiVersion":"vigil.error/v0","error":{"code":"stale_testimony","message":"older"}}`)
	}))
	t.Cleanup(srv.Close)

	code, out, errOut := exec(t, "scan", "--json", "--config", cfg,
		"--push", srv.URL, "--token-file", writeToken(t, 0o600))
	if code != 8 {
		t.Errorf("exit %d, want 8 (the document is still printed)", code)
	}
	if !strings.Contains(out, `"apiVersion": "cubit.scan/v0"`) || !strings.HasSuffix(out, "}\n") {
		t.Errorf("the document must be whole on stdout:\n%s", out)
	}
	if !strings.Contains(errOut, "HTTP 409") || !strings.Contains(errOut, "stale_testimony") {
		t.Errorf("stderr does not name the status and Vigil's code: %q", errOut)
	}
	if !strings.Contains(errOut, "the scan result is still valid") {
		t.Errorf("stderr does not say the result stands: %q", errOut)
	}
	if strings.Contains(errOut, cliToken) || strings.Contains(out, cliToken) {
		t.Error("the token reached the output")
	}
	lines := strings.Split(strings.TrimSuffix(errOut, "\n"), "\n")
	if last := lines[len(lines)-1]; !strings.HasPrefix(last, "cubit: push failed: HTTP 409: stale_testimony") {
		t.Errorf("the push line does not name the status and the code: %q", errOut)
	}
}

func TestScanPushPreflightRefusalsAreExit4AndScanNothing(t *testing.T) {
	cfg, tree := tfConfig(t)
	rec := &pushRecorder{}
	srv := pushServer(t, rec)
	loose := writeToken(t, 0o644)
	missing := filepath.Join(t.TempDir(), "nope")
	cases := map[string]struct{ url, token, want string }{
		"loose token":   {srv.URL, loose, "mode 0644"},
		"missing token": {srv.URL, missing, "no such file"},
		"userinfo":      {strings.Replace(srv.URL, "http://", "http://u:secret@", 1), writeToken(t, 0o600), "user information"},
		"query":         {srv.URL + "?x=1", writeToken(t, 0o600), "user information"},
		"fragment":      {srv.URL + "#f", writeToken(t, 0o600), "user information"},
		"ftp":           {strings.Replace(srv.URL, "http://", "ftp://", 1), writeToken(t, 0o600), "http or https"},
		"no scheme":     {"example.invalid:10082", writeToken(t, 0o600), "http or https"},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			code, out, errOut := exec(t, "scan", "--config", cfg, "--push", c.url, "--token-file", c.token)
			if code != 4 || out != "" {
				t.Errorf("exit %d stdout %q, want 4 and nothing scanned", code, out)
			}
			if !strings.Contains(errOut, c.want) {
				t.Errorf("stderr %q does not say %q", errOut, c.want)
			}
			if strings.Contains(errOut, cliToken) || strings.Contains(errOut, tree) {
				t.Errorf("stderr echoes the token or the scanned tree: %q", errOut)
			}
		})
	}
	if hits, _, _, _ := rec.state(); hits != 0 {
		t.Errorf("%d requests reached the wire before the flags were valid", hits)
	}
}

func TestPushAndTokenFileGoTogether(t *testing.T) {
	cfg, _ := tfConfig(t)
	srv := pushServer(t, &pushRecorder{})
	for name, args := range map[string][]string{
		"url only":   {"scan", "--config", cfg, "--push", srv.URL},
		"token only": {"scan", "--config", cfg, "--token-file", writeToken(t, 0o600)},
		"serve url":  {"serve", "--config", cfg, "--listen", "127.0.0.1:0", "--push", srv.URL},
	} {
		code, out, errOut := exec(t, args...)
		if code != 3 || out != "" || !strings.Contains(errOut, "--push and --token-file go together") {
			t.Errorf("%s: exit %d stdout %q stderr %q", name, code, out, errOut)
		}
	}
}

// A serve that cannot use its push settings never opens the listener.
func TestServePushPreflightIsExit5(t *testing.T) {
	d := t.TempDir()
	cfg := writeCfg(t, "apiVersion: cubit.config/v0\nroots:\n  - {alias: p, path: "+d+", mode: sccache}\n")
	code, out, errOut := exec(t, "serve", "--config", cfg, "--listen", "127.0.0.1:0",
		"--push", "http://127.0.0.1:1", "--token-file", writeToken(t, 0o644))
	if code != 5 || out != "" || !strings.Contains(errOut, "mode 0644") || strings.Count(errOut, "\n") != 1 {
		t.Errorf("exit %d stdout %q stderr %q", code, out, errOut)
	}
	if strings.Contains(errOut, cliToken) {
		t.Error("the token reached stderr")
	}
}

// serve pushes after every scan and keeps scanning after a refusal, with one
// log line that names the code and not the token.
func TestServePushEveryScanAndKeepScanning(t *testing.T) {
	tree := t.TempDir()
	if err := os.MkdirAll(filepath.Join(tree, "app", "target", "debug"), 0o755); err != nil {
		t.Fatal(err)
	}
	cfgFile := writeCfg(t, "apiVersion: cubit.config/v0\nroots:\n  - {alias: p, path: "+tree+", mode: sccache}\n")
	data, err := os.ReadFile(cfgFile)
	if err != nil {
		t.Fatal(err)
	}
	cfg, fs := config.Parse(data)
	if cfg == nil {
		t.Fatalf("config findings: %v", fs)
	}
	if fs = config.Check(cfg, home()); config.HasErrors(fs) {
		t.Fatalf("config findings: %v", fs)
	}
	spec, err := scan.FromConfig(cfg, home())
	if err != nil {
		t.Fatal(err)
	}

	var fail bool
	var mu sync.Mutex
	var hits int
	var bodies [][]byte
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		mu.Lock()
		hits++
		bodies = append(bodies, body)
		refuse := fail
		mu.Unlock()
		if refuse {
			w.WriteHeader(http.StatusConflict)
			_, _ = io.WriteString(w, `{"apiVersion":"vigil.error/v0","error":{"code":"stale_testimony"}}`)
			return
		}
		w.WriteHeader(http.StatusAccepted)
		_, _ = io.WriteString(w, `{"apiVersion":"vigil.receipt/v0"}`)
	}))
	t.Cleanup(srv.Close)

	client, err := push.New(srv.URL, writeToken(t, 0o600))
	if err != nil {
		t.Fatal(err)
	}
	var logs bytes.Buffer
	log := slog.New(slog.NewTextHandler(&logs, &slog.HandlerOptions{Level: slog.LevelDebug}))
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	listening := make(chan string, 1)
	done := make(chan error, 1)
	go func() {
		done <- serve.Run(ctx, serve.Options{
			Spec: spec, Interval: time.Hour, Addr: "127.0.0.1:0",
			ConfigName: "cubit.yaml", Log: log, Info: version.Get(),
			Wait:     func(time.Duration) time.Duration { return 5 * time.Millisecond },
			Listen:   func(string) (net.Listener, error) { return net.Listen("tcp", "127.0.0.1:0") },
			OnListen: func(addr string) { listening <- addr },
			OnScan:   pushAfterScan(ctx, client, log),
		})
	}()
	select {
	case <-listening:
	case err := <-done:
		t.Fatalf("serve returned before listening: %v", err)
	case <-time.After(5 * time.Second):
		t.Fatal("serve never listened")
	}

	if !waitFor(2*time.Second, func() bool { mu.Lock(); defer mu.Unlock(); return hits >= 1 }) {
		t.Fatal("no push arrived")
	}
	mu.Lock()
	fail = true
	mu.Unlock()
	if !waitFor(2*time.Second, func() bool {
		mu.Lock()
		defer mu.Unlock()
		return hits >= 3
	}) {
		mu.Lock()
		n := hits
		mu.Unlock()
		t.Fatalf("scanning stopped after a refused push (%d pushes)", n)
	}
	cancel()
	if err := <-done; err != nil {
		t.Fatalf("serve: %v", err)
	}

	mu.Lock()
	defer mu.Unlock()
	if len(bodies) == 0 || !bytes.Contains(bodies[0], []byte(`"apiVersion": "cubit.scan/v0"`)) {
		t.Errorf("the first push body is not the scan document: %s", bodies[0])
	}
	text := logs.String()
	if !strings.Contains(text, "stale_testimony") || !strings.Contains(text, "scanning continues") {
		t.Errorf("the refusal is not logged with its code: %s", text)
	}
	if strings.Contains(text, cliToken) {
		t.Error("the log carries the token")
	}
}

func waitFor(within time.Duration, cond func() bool) bool {
	deadline := time.Now().Add(within)
	for time.Now().Before(deadline) {
		if cond() {
			return true
		}
		time.Sleep(2 * time.Millisecond)
	}
	return cond()
}

// TestServeCLIPushesTheDocument runs serve --push through the real command
// tree: the push hook is wired where the CLI wires it, and the bytes sent are
// the document's own JSON, not a hand-built body.
func TestServeCLIPushesTheDocument(t *testing.T) {
	rec := &pushRecorder{}
	srv := pushServer(t, rec)
	done := runServeCLI(t, serveCLIConfig(t), srv.URL)
	if !waitFor(10*time.Second, func() bool {
		hits, _, _, _ := rec.state()
		return hits >= 1
	}) {
		t.Fatal("serve never pushed; the push hook is not wired")
	}
	checkPushedDocument(t, rec)
	stopServe(t, done)
}

// serveCLIConfig is a config with one usable root and the host slug the test
// receiver expects, written where --config reads it.
func serveCLIConfig(t *testing.T) string {
	t.Helper()
	tree := t.TempDir()
	if err := os.MkdirAll(filepath.Join(tree, "app", "target", "debug"), 0o755); err != nil {
		t.Fatal(err)
	}
	return writeCfg(t, "apiVersion: cubit.config/v0\nhost: lab\nroots:\n  - {alias: p, path: "+tree+", mode: sccache}\n")
}

// runServeCLI starts the command tree's serve and returns its exit code.
func runServeCLI(t *testing.T, cfg, url string) <-chan int {
	t.Helper()
	token := writeToken(t, 0o600)
	done := make(chan int, 1)
	go func() {
		code, _, _ := exec(t, "serve", "--config", cfg, "--listen", "127.0.0.1:0",
			"--push", url, "--token-file", token)
		done <- code
	}()
	return done
}

// checkPushedDocument proves the request carried the file's token to the route
// and the body is the scan document's own canonical JSON.
func checkPushedDocument(t *testing.T, rec *pushRecorder) {
	t.Helper()
	_, body, auth, path := rec.state()
	if path != push.Route || auth != "Bearer "+cliToken {
		t.Errorf("path %q auth %q", path, auth)
	}
	doc, err := scan.Decode(bytes.NewReader(body))
	if err != nil {
		t.Fatalf("the pushed body is not a scan document: %v", err)
	}
	canonical, err := doc.JSON()
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(body, canonical) {
		t.Error("the pushed bytes are not the document's own JSON")
	}
}

// stopServe ends the loop as a supervisor's signal does and wants a clean exit.
func stopServe(t *testing.T, done <-chan int) {
	t.Helper()
	if err := syscall.Kill(os.Getpid(), syscall.SIGTERM); err != nil {
		t.Fatal(err)
	}
	select {
	case code := <-done:
		if code != 0 {
			t.Errorf("serve exit %d, want 0 on SIGTERM", code)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("serve did not stop on SIGTERM")
	}
}

// TestPushNeedsAVigilSlugHost: a push with no host or a host Vigil cannot spell
// is refused at preflight, before the scan and before any request.
func TestPushNeedsAVigilSlugHost(t *testing.T) {
	tree := t.TempDir()
	noHost := writeCfg(t, "apiVersion: cubit.config/v0\nroots:\n  - {alias: p, path: "+tree+", mode: sccache}\n")
	badHost := writeCfg(t, "apiVersion: cubit.config/v0\nhost: 9lab\nroots:\n  - {alias: p, path: "+tree+", mode: sccache}\n")
	rec := &pushRecorder{}
	srv := pushServer(t, rec)
	token := writeToken(t, 0o600)
	for name, c := range map[string]struct {
		args []string
		code int
	}{
		"scan without host":     {[]string{"scan", "--config", noHost}, 4},
		"scan with a bad host":  {[]string{"scan", "--config", badHost}, 4},
		"serve without host":    {[]string{"serve", "--config", noHost, "--listen", "127.0.0.1:0"}, 5},
		"serve with a bad host": {[]string{"serve", "--config", badHost, "--listen", "127.0.0.1:0"}, 5},
	} {
		t.Run(name, func(t *testing.T) {
			args := append(append([]string{}, c.args...), "--push", srv.URL, "--token-file", token)
			code, out, _ := execWithin(t, 10*time.Second, args...)
			if code != c.code || out != "" {
				t.Fatalf("exit %d stdout %q, want %d", code, out, c.code)
			}
			if hits, _, _, _ := rec.state(); hits != 0 {
				t.Fatalf("%d requests reached the wire", hits)
			}
		})
	}
}

// execWithin runs the command tree and fails if it has not returned in time.
func execWithin(t *testing.T, within time.Duration, args ...string) (int, string, string) {
	t.Helper()
	type result struct {
		code int
		out  string
		err  string
	}
	done := make(chan result, 1)
	go func() {
		code, out, errOut := exec(t, args...)
		done <- result{code, out, errOut}
	}()
	select {
	case got := <-done:
		return got.code, got.out, got.err
	case <-time.After(within):
		t.Fatalf("%v did not return in %v", args, within)
		return 0, "", ""
	}
}
