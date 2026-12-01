package push

import (
	"bytes"
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

const testToken = "test-token-from-file"

func tokenFile(t *testing.T, mode os.FileMode) string {
	t.Helper()
	p := filepath.Join(t.TempDir(), "token")
	if err := os.WriteFile(p, []byte(testToken+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(p, mode); err != nil {
		t.Fatal(err)
	}
	return p
}

// newClient builds a client against rawURL with a good token file.
func newClient(t *testing.T, rawURL string) *Client {
	t.Helper()
	c, err := New(rawURL, tokenFile(t, 0o600))
	if err != nil {
		t.Fatal(err)
	}
	return c
}

// errorDoc is the refusal body Vigil sends.
func errorDoc(code string) string {
	return `{"apiVersion":"vigil.error/v0","error":{"code":"` + code + `","message":"refused"}}`
}

// recorder captures one request and counts every hit.
type recorder struct {
	mu     sync.Mutex
	hits   int
	method string
	path   string
	auth   string
	ctype  string
	body   []byte
}

func (r *recorder) record(req *http.Request) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.hits++
	r.method = req.Method
	r.path = req.URL.Path
	r.auth = req.Header.Get("Authorization")
	r.ctype = req.Header.Get("Content-Type")
	r.body, _ = io.ReadAll(req.Body)
}

func (r *recorder) count() int {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.hits
}

func serve(t *testing.T, status int, answer string, rec *recorder) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		rec.record(r)
		w.WriteHeader(status)
		_, _ = io.WriteString(w, answer)
	}))
	t.Cleanup(srv.Close)
	return srv
}

var pushed = []byte("{\n  \"apiVersion\": \"cubit.scan/v0\"\n}\n")

// answerCase is one answer the record names.
type answerCase struct {
	name       string
	status     int
	answer     string
	wantStatus int
	wantCode   string
	ok         bool
}

// Every answer the record names: one request each, the status and, when the
// body is a vigil.error/v0, Vigil's code. No answer is retried.
func TestEveryAnswerIsOneAttemptWithItsStatusAndCode(t *testing.T) {
	receipt := `{"apiVersion":"vigil.receipt/v0","source":"cubit","generated_at":"2026-01-15T12:00:00Z","received_at":"2026-01-15T12:00:01Z"}`
	cases := []answerCase{
		{"accepted", http.StatusAccepted, receipt, 0, "", true},
		{"stale testimony", http.StatusConflict, errorDoc("stale_testimony"), 409, "stale_testimony", false},
		{"unauthorized", http.StatusUnauthorized, errorDoc("unauthorized"), 401, "unauthorized", false},
		{"host mismatch", http.StatusForbidden, errorDoc("host_mismatch"), 403, "host_mismatch", false},
		{"too large", http.StatusRequestEntityTooLarge, errorDoc("body_cap"), 413, "body_cap", false},
		{"server error", http.StatusInternalServerError, "", 500, "", false},
		{"refusal without a code", http.StatusBadRequest, `not json`, 400, "", false},
		{"wrong receipt major", http.StatusAccepted, `{"apiVersion":"vigil.receipt/v1"}`, 202, "", false},
		{"receipt absent", http.StatusAccepted, ``, 202, "", false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) { runAnswerCase(t, c) })
	}
}

func runAnswerCase(t *testing.T, c answerCase) {
	rec := &recorder{}
	srv := serve(t, c.status, c.answer, rec)
	err := newClient(t, srv.URL).Push(context.Background(), pushed)
	if c.ok {
		if err != nil {
			t.Fatalf("accepted answer: %v", err)
		}
	} else if !checkError(t, err, c.wantStatus, c.wantCode) {
		return
	}
	checkRequest(t, rec)
}

// checkError proves the error is a *Error with the status and code wanted, and
// that it never carries the token.
func checkError(t *testing.T, err error, wantStatus int, wantCode string) bool {
	t.Helper()
	var pe *Error
	if !asPushError(t, err, &pe) {
		return false
	}
	if pe.Status != wantStatus || pe.Code != wantCode {
		t.Errorf("status %d code %q, want %d %q (%v)", pe.Status, pe.Code, wantStatus, wantCode, pe)
	}
	if strings.Contains(pe.Error(), testToken) {
		t.Errorf("the error carries the token: %q", pe.Error())
	}
	return true
}

// checkRequest proves the one request carried the document and the token.
func checkRequest(t *testing.T, rec *recorder) {
	t.Helper()
	if rec.count() != 1 {
		t.Errorf("%d requests, want exactly 1: a push is one attempt, never a retry loop", rec.count())
	}
	if rec.method != http.MethodPost || rec.path != Route {
		t.Errorf("%s %s, want POST %s", rec.method, rec.path, Route)
	}
	if rec.auth != "Bearer "+testToken {
		t.Errorf("Authorization = %q, want the bearer token from the file", rec.auth)
	}
	if rec.ctype != "application/json" {
		t.Errorf("Content-Type = %q", rec.ctype)
	}
	if string(rec.body) != string(pushed) {
		t.Errorf("body differs from the document:\n%s", rec.body)
	}
}

func asPushError(t *testing.T, err error, into **Error) bool {
	t.Helper()
	if err == nil {
		t.Fatal("want an error")
	}
	pe := &Error{}
	if !errors.As(err, &pe) {
		t.Fatalf("%T, want *Error", err)
	}
	*into = pe
	return true
}

// A redirect is never followed: the answer is the 3xx itself and the target is
// never contacted.
func TestARedirectIsNotFollowed(t *testing.T) {
	rec := &recorder{}
	target := serve(t, http.StatusOK, "hit", rec)
	redirect := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, target.URL+"/v0/testimony/cubit", http.StatusFound)
	}))
	t.Cleanup(redirect.Close)

	err := newClient(t, redirect.URL).Push(context.Background(), pushed)
	var pe *Error
	if !asPushError(t, err, &pe) || pe.Status != http.StatusFound {
		t.Fatalf("%v, want an error naming HTTP 302", err)
	}
	if rec.count() != 0 {
		t.Errorf("the redirect target was contacted %d times", rec.count())
	}
}

// A server slower than the deadline is a timeout, and the connection is not
// held past it.
func TestASlowServerIsATimeout(t *testing.T) {
	release := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		<-release
		w.WriteHeader(http.StatusAccepted)
		_, _ = io.WriteString(w, `{"apiVersion":"vigil.receipt/v0"}`)
	}))
	t.Cleanup(func() { close(release); srv.Close() })

	client := newClient(t, srv.URL)
	client.http.Timeout = 20 * time.Millisecond
	err := client.Push(context.Background(), pushed)
	var pe *Error
	if !asPushError(t, err, &pe) || pe.Code != "timeout" || pe.Status != 0 {
		t.Fatalf("%v, want a timeout", err)
	}
	if strings.Contains(pe.Error(), testToken) || strings.Contains(pe.Error(), srv.URL) {
		t.Errorf("the timeout error carries the token or the address: %q", pe.Error())
	}
}

// The answer read is capped, whatever the status.
func TestAHugeAnswerIsCapped(t *testing.T) {
	rec := &recorder{}
	srv := serve(t, http.StatusAccepted, strings.Repeat("x", MaxResponseBytes+1), rec)
	err := newClient(t, srv.URL).Push(context.Background(), pushed)
	var pe *Error
	if !asPushError(t, err, &pe) || pe.Status != http.StatusAccepted {
		t.Fatalf("%v, want a capped answer", err)
	}
	if !strings.Contains(pe.Error(), "bytes") {
		t.Errorf("%v does not say the answer was over the cap", pe)
	}
}

// A URL that could smuggle a credential or a duplicated query is refused
// before any request leaves the process.
func TestEndpointRefusals(t *testing.T) {
	rec := &recorder{}
	srv := serve(t, http.StatusAccepted, `{"apiVersion":"vigil.receipt/v0"}`, rec)
	cases := map[string]string{
		"userinfo":  strings.Replace(srv.URL, "http://", "http://user:secret@", 1),
		"query":     srv.URL + "?x=1",
		"fragment":  srv.URL + "#note",
		"ftp":       strings.Replace(srv.URL, "http://", "ftp://", 1),
		"no scheme": "example.invalid:10082",
		"no host":   "http://",
		"opaque":    "http:example.invalid",
	}
	for name, raw := range cases {
		t.Run(name, func(t *testing.T) {
			c, err := New(raw, tokenFile(t, 0o600))
			if err == nil {
				t.Fatal("the URL was accepted")
			}
			if c != nil {
				t.Error("a refused URL still built a client")
			}
			if !strings.Contains(err.Error(), "--push") || strings.Contains(err.Error(), "secret") {
				t.Errorf("error %q does not point at --push, or echoes the URL", err)
			}
		})
	}
	if rec.count() != 0 {
		t.Errorf("a refused URL reached the wire %d times", rec.count())
	}
}

// The base URL may carry a path prefix and a trailing slash; the route is
// appended exactly once.
func TestEndpointJoin(t *testing.T) {
	for base, wantPath := range map[string]string{
		"":       Route,
		"/":      Route,
		"/base":  "/base" + Route,
		"/base/": "/base" + Route,
	} {
		t.Run(wantPath, func(t *testing.T) {
			rec := &recorder{}
			srv := serve(t, http.StatusAccepted, `{"apiVersion":"vigil.receipt/v0"}`, rec)
			if err := newClient(t, srv.URL+base).Push(context.Background(), pushed); err != nil {
				t.Fatal(err)
			}
			if rec.path != wantPath {
				t.Errorf("path %q, want %q", rec.path, wantPath)
			}
		})
	}
}

// The token file is the only source of the token, and a file another user
// could read is refused.
func TestTokenFileRules(t *testing.T) {
	cases := []struct {
		name string
		make func(*testing.T) string
		ok   bool
		want string
	}{
		{"0600", func(t *testing.T) string { return tokenFile(t, 0o600) }, true, ""},
		{"0400", func(t *testing.T) string { return tokenFile(t, 0o400) }, true, ""},
		{"0644", func(t *testing.T) string { return tokenFile(t, 0o644) }, false, "mode 0644"},
		{"0660", func(t *testing.T) string { return tokenFile(t, 0o660) }, false, "mode 0660"},
		{"0700", func(t *testing.T) string { return tokenFile(t, 0o700) }, false, "mode 0700"},
		{"missing", func(t *testing.T) string { return filepath.Join(t.TempDir(), "nope") }, false, "no such file"},
		{"directory", func(t *testing.T) string { return t.TempDir() }, false, "not a regular file"},
		{"empty", func(t *testing.T) string {
			p := filepath.Join(t.TempDir(), "token")
			if err := os.WriteFile(p, []byte("\n"), 0o600); err != nil {
				t.Fatal(err)
			}
			return p
		}, false, "empty"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			_, err := New("http://127.0.0.1:1", c.make(t))
			if c.ok {
				if err != nil {
					t.Fatalf("a %s file was refused: %v", c.name, err)
				}
				return
			}
			if err == nil {
				t.Fatalf("a %s file was accepted", c.name)
			}
			if !strings.Contains(err.Error(), c.want) {
				t.Errorf("%v does not say %q", err, c.want)
			}
			if strings.Contains(err.Error(), testToken) {
				t.Errorf("the error carries the token: %q", err)
			}
		})
	}
}

// The deadline is the documented 10s, the answer cap is 64 KiB, environment
// proxies are ignored, and redirects are refused by the client itself.
func TestClientCeilings(t *testing.T) {
	c := newClient(t, "http://127.0.0.1:1")
	if c.http.Timeout != 10*time.Second {
		t.Errorf("timeout %v, want 10s", c.http.Timeout)
	}
	if MaxResponseBytes != 64<<10 {
		t.Errorf("MaxResponseBytes = %d, want 64 KiB", MaxResponseBytes)
	}
	if c.http.CheckRedirect == nil {
		t.Fatal("no redirect policy")
	}
	if got := c.http.CheckRedirect(nil, nil); !errors.Is(got, http.ErrUseLastResponse) {
		t.Errorf("redirect policy %v, want ErrUseLastResponse", got)
	}
	tr, ok := c.http.Transport.(*http.Transport)
	if !ok {
		t.Fatalf("transport %T, want *http.Transport", c.http.Transport)
	}
	if tr.Proxy != nil {
		t.Errorf("the transport has a proxy function; the environment's proxy variables must be ignored")
	}
}

// The receipt is decoded, not trusted: only apiVersion is read, so an unknown
// member neither breaks a valid receipt nor reaches the caller.
func TestReceiptIgnoresUnknownMembers(t *testing.T) {
	rec := &recorder{}
	answer := `{"apiVersion":"vigil.receipt/v0","future":true,"nested":{"x":1}}`
	srv := serve(t, http.StatusAccepted, answer, rec)
	if err := newClient(t, srv.URL).Push(context.Background(), pushed); err != nil {
		t.Fatal(err)
	}
}

// An answer over the cap is refused without waiting for the rest: the server
// sends cap+1 bytes, then holds the connection, and the client returns the
// over-cap error long before its deadline while the connection closes.
func TestAnOverCapAnswerIsNotDrained(t *testing.T) {
	held := make(chan struct{})
	closed := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusAccepted)
		_, _ = w.Write(bytes.Repeat([]byte("x"), MaxResponseBytes+1))
		w.(http.Flusher).Flush()
		select {
		case <-r.Context().Done():
		case <-held:
		}
		close(closed)
	}))
	t.Cleanup(func() { close(held); srv.Close() })

	client := newClient(t, srv.URL)
	start := time.Now()
	err := client.Push(context.Background(), pushed)
	elapsed := time.Since(start)
	var pe *Error
	if !asPushError(t, err, &pe) || !strings.Contains(pe.Error(), "bytes") {
		t.Fatalf("%v, want the over-cap error", err)
	}
	if elapsed > Timeout/2 {
		t.Errorf("the push took %v: the rest of an over-cap answer was awaited", elapsed)
	}
	select {
	case <-closed:
	case <-time.After(5 * time.Second):
		t.Error("the connection was not closed after the over-cap answer")
	}
}

// The token comes from the file and nowhere else: a variable of every plausible
// name is set to another value, and the request still carries the file's token.
func TestTheTokenNeverComesFromTheEnvironment(t *testing.T) {
	for _, name := range []string{"CUBIT_PUSH_TOKEN", "CUBIT_TOKEN", "VIGIL_TOKEN", "VIGIL_TESTIMONY_TOKEN"} {
		t.Setenv(name, "environment-token-value")
	}
	rec := &recorder{}
	srv := serve(t, http.StatusAccepted, `{"apiVersion":"vigil.receipt/v0"}`, rec)
	if err := newClient(t, srv.URL).Push(context.Background(), pushed); err != nil {
		t.Fatal(err)
	}
	if rec.auth != "Bearer "+testToken {
		t.Errorf("Authorization = %q, want the file's token", rec.auth)
	}
	if strings.Contains(rec.auth, "environment-token-value") {
		t.Error("the token came from the environment")
	}
}

// TestTokenFileIsOpenedOnceAndNotThroughASymlink: the file that is checked is
// the file that is read, and a symlink is refused where the platform can.
func TestTokenFileIsOpenedOnceAndNotThroughASymlink(t *testing.T) {
	dir := t.TempDir()
	target := filepath.Join(dir, "target.token")
	if err := os.WriteFile(target, []byte(testToken), 0o600); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(dir, "link.token")
	if err := os.Symlink(target, link); err != nil {
		t.Skip("symlinks unavailable")
	}
	if _, err := New("http://127.0.0.1:1", link); err == nil {
		t.Fatal("a symlinked token file was accepted")
	} else if !strings.Contains(err.Error(), "is a symlink") {
		t.Fatalf("symlink refusal = %q", err)
	}
}

// TestTokenCharacters: one token, no interior whitespace, no control character.
func TestTokenCharacters(t *testing.T) {
	for name, body := range map[string]string{
		"space":    testToken + " x",
		"newline":  testToken + "\n" + "x",
		"tab":      testToken + "\t" + "x",
		"control":  testToken + "\x01" + "x",
		"carriage": testToken + "\r" + "x",
	} {
		t.Run(name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "token")
			if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
				t.Fatal(err)
			}
			_, err := New("http://127.0.0.1:1", path)
			if err == nil {
				t.Fatal("accepted, want a refusal")
			}
			if strings.Contains(err.Error(), testToken) {
				t.Fatalf("the error carries the token: %q", err.Error())
			}
		})
	}
	// A single trailing newline is not part of the token.
	path := filepath.Join(t.TempDir(), "token")
	if err := os.WriteFile(path, []byte(testToken+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := New("http://127.0.0.1:1", path); err != nil {
		t.Fatalf("a trailing newline was refused: %v", err)
	}
}

// TestATokenOverTheCapIsRefused: one token, not a list.
func TestATokenOverTheCapIsRefused(t *testing.T) {
	path := filepath.Join(t.TempDir(), "token")
	if err := os.WriteFile(path, []byte(strings.Repeat("a", maxTokenBytes+1)), 0o600); err != nil {
		t.Fatal(err)
	}
	_, err := New("http://127.0.0.1:1", path)
	if err == nil || !strings.Contains(err.Error(), "over 4096 bytes") {
		t.Fatalf("got %v, want the cap refusal", err)
	}
}

// TestTheOpenedFileIsWhatIsChecked: the descriptor returned by the opener is
// what the mode check and the read see, even when the path now names another
// file.
func TestTheOpenedFileIsWhatIsChecked(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "named.token")
	opened := filepath.Join(dir, "opened.token")
	if err := os.WriteFile(path, []byte("path-secret"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(opened, []byte("opened-secret"), 0o600); err != nil {
		t.Fatal(err)
	}
	open := func(string) (*os.File, error) { return os.Open(opened) }
	token, err := readTokenWith(path, open)
	if err != nil {
		t.Fatalf("the opened file's mode was not the one checked: %v", err)
	}
	if token != "opened-secret" {
		t.Fatalf("token = %q, want the opened file's token", token)
	}
	if err := os.Chmod(opened, 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := readTokenWith(path, open); err == nil {
		t.Fatal("a loosened opened file was accepted")
	}
}

// TestCheckHostLength: Vigil caps a Cubit push host at 26 characters, so
// "cubit-" plus the host still fits a summary subject slug.
func TestCheckHostLength(t *testing.T) {
	host := func(n int) string { return "a" + strings.Repeat("b", n-1) }
	if err := CheckHost(host(26)); err != nil {
		t.Fatalf("26 characters refused: %v", err)
	}
	if err := CheckHost(host(27)); err == nil {
		t.Fatal("27 characters accepted")
	}
}
