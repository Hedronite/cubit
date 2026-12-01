// Package push sends one cubit.scan/v0 document to Vigil's testimony route.
//
// The client is deliberately small: one POST per scan, no retries, no
// redirects, a fixed deadline and a capped response read. The token comes from
// a file of mode 0600 or tighter and is never taken from argv or the
// environment; an Error never carries it.
package push

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"regexp"
	"strings"
	"time"
	"unicode"
)

// Route is the testimony path a push is POSTed to.
const Route = "/v0/testimony/cubit"

// ReceiptAPIVersion is the only receipt major the client accepts.
const ReceiptAPIVersion = "vigil.receipt/v0"

// ErrorAPIVersion is the error document a refusal carries.
const ErrorAPIVersion = "vigil.error/v0"

// MaxResponseBytes caps how much of an answer is read, accepted or refused.
const MaxResponseBytes = 64 << 10

// Timeout bounds one attempt: the call and the answer read together.
const Timeout = 10 * time.Second

// maxTokenBytes bounds the token file read.
const maxTokenBytes = 4096

// Error is a push that did not complete. Status is the HTTP status of the
// answer, or zero when none was read. Code is Vigil's error code when the
// answer carried one, or the client's own word when the failure happened
// before an answer. Nothing in it is the token or the URL.
type Error struct {
	Status int
	Code   string
	Text   string
}

func (e *Error) Error() string {
	s := "push failed"
	if e.Status != 0 {
		s += fmt.Sprintf(": HTTP %d", e.Status)
	}
	if e.Code != "" {
		s += ": " + e.Code
	}
	if e.Text != "" {
		s += ": " + e.Text
	}
	return s
}

// Client pushes scan documents to one Vigil listener.
type Client struct {
	target string
	token  string
	http   *http.Client
}

// New validates the URL and reads the token. A token file looser than 0600 is
// refused before anything is sent. The token is held in memory only.
func New(rawURL, tokenFile string) (*Client, error) {
	target, err := endpoint(rawURL)
	if err != nil {
		return nil, err
	}
	token, err := readToken(tokenFile)
	if err != nil {
		return nil, err
	}
	// No proxy: the environment's HTTP_PROXY, HTTPS_PROXY and NO_PROXY are
	// ignored, so a plain-http push never hands the bearer token to a proxy the
	// operator did not choose. The other defaults (dial, TLS, limits) stay.
	transport := http.DefaultTransport.(*http.Transport).Clone()
	transport.Proxy = nil
	return &Client{
		target: target,
		token:  token,
		http: &http.Client{
			Timeout:       Timeout,
			CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
			Transport:     transport,
		},
	}, nil
}

// endpoint checks the URL and appends the testimony route. A URL with user
// information, a query or a fragment is refused: the first can carry a
// credential, and the other two would be silently dropped or duplicated by the
// join. The message never echoes the URL, which may hold one.
func endpoint(raw string) (string, error) {
	u, err := url.Parse(raw)
	if err != nil || u.Opaque != "" || u.Host == "" || u.User != nil || u.RawQuery != "" || u.ForceQuery || u.Fragment != "" || (u.Scheme != "http" && u.Scheme != "https") {
		return "", errors.New("--push must be an http or https URL with no user information, query or fragment")
	}
	u.Path = strings.TrimRight(u.Path, "/") + Route
	u.RawPath = ""
	return u.String(), nil
}

// readToken reads the token through the platform's opener.
func readToken(file string) (string, error) {
	return readTokenWith(file, openToken)
}

// readTokenWith reads the token by opening the file once, checking the opened
// file (not a path that could change between a stat and a read), and reading
// from that descriptor. The open refuses a symlink and does not block on a FIFO
// where the platform can. The messages name the file and its mode, never its
// contents.
func readTokenWith(file string, open func(string) (*os.File, error)) (string, error) {
	f, err := open(file)
	if err != nil {
		if isSymlink(err) {
			return "", fmt.Errorf("--token-file %s: is a symlink; pass the token file itself", file)
		}
		return "", fmt.Errorf("--token-file %s: %s; create it with the token Vigil issued and mode 0600", file, errReason(err))
	}
	defer func() { _ = f.Close() }()
	if err := checkTokenFile(file, f); err != nil {
		return "", err
	}
	return tokenText(file, f)
}

// checkTokenFile holds the opened descriptor, not the path, to a regular file of
// mode 0600 or tighter.
func checkTokenFile(file string, f *os.File) error {
	fi, err := f.Stat()
	if err != nil {
		return fmt.Errorf("--token-file %s: %s", file, errReason(err))
	}
	if !fi.Mode().IsRegular() {
		return fmt.Errorf("--token-file %s: not a regular file; pass the file that holds the token", file)
	}
	if perm := fi.Mode().Perm(); perm&^0o600 != 0 {
		return fmt.Errorf("--token-file %s: mode %04o is looser than 0600, so another user could read the token; restrict it, for example chmod 600 %s", file, perm, file)
	}
	return nil
}

// tokenText reads one token from the descriptor, bounded and character-checked.
func tokenText(file string, f *os.File) (string, error) {
	b, err := io.ReadAll(io.LimitReader(f, maxTokenBytes+1))
	if err != nil {
		return "", fmt.Errorf("--token-file %s: %s", file, errReason(err))
	}
	if len(b) > maxTokenBytes {
		return "", fmt.Errorf("--token-file %s: over %d bytes; write one token, not a list", file, maxTokenBytes)
	}
	token := strings.TrimSpace(string(b))
	if token == "" {
		return "", fmt.Errorf("--token-file %s: empty; write the token Vigil issued for this host", file)
	}
	if strings.IndexFunc(token, func(r rune) bool { return unicode.IsSpace(r) || unicode.IsControl(r) }) >= 0 {
		return "", fmt.Errorf("--token-file %s: the token has whitespace or control characters; write one token with no spaces", file)
	}
	return token, nil
}

// hostSlug is Vigil's cap for a Cubit push host: a drift witness is
// "cubit-" plus the host, and a summary subject slug is 32 characters.
var hostSlug = regexp.MustCompile(`^[a-z][a-z0-9-]{0,25}$`)

// CheckHost refuses a push when the document's host is unset or is not a Vigil
// slug. Vigil files testimony by that slug, so a host Cubit cannot spell is a
// configuration error rather than a push that would be refused one attempt later.
func CheckHost(host string) error {
	if host == "" {
		return errors.New("--push needs a host in the config: set host: to this machine's Vigil slug")
	}
	if !hostSlug.MatchString(host) {
		return errors.New("the config host is not a Vigil push host slug (^[a-z][a-z0-9-]{0,25}$, at most 26 characters): use lowercase letters, digits and hyphens, starting with a letter")
	}
	return nil
}

func errReason(err error) string {
	var pe *os.PathError
	if errors.As(err, &pe) {
		return pe.Err.Error()
	}
	return err.Error()
}

// Push sends body, which must be the bytes `cubit scan --json` prints, once.
// A 202 with a vigil.receipt/v0 answer is success; everything else, a
// redirect included, is an *Error.
func (c *Client) Push(ctx context.Context, body []byte) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.target, bytes.NewReader(body))
	if err != nil {
		return &Error{Text: "the request could not be built"}
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+c.token)
	resp, err := c.http.Do(req)
	if err != nil {
		return transportError(err)
	}
	defer func() { _ = resp.Body.Close() }()
	answer, err := io.ReadAll(io.LimitReader(resp.Body, MaxResponseBytes+1))
	if err != nil {
		return &Error{Status: resp.StatusCode, Text: "the answer could not be read"}
	}
	if len(answer) > MaxResponseBytes {
		return &Error{Status: resp.StatusCode, Text: fmt.Sprintf("the answer is over %d bytes", MaxResponseBytes)}
	}
	if resp.StatusCode == http.StatusAccepted {
		return receipt(answer)
	}
	return &Error{Status: resp.StatusCode, Code: errorCode(answer)}
}

// receipt accepts a 202 only when it is a vigil.receipt/v0. Only apiVersion is
// read: the rest of the receipt is Vigil's to define.
func receipt(answer []byte) error {
	var r struct {
		APIVersion string `json:"apiVersion"`
	}
	if json.Unmarshal(answer, &r) != nil || r.APIVersion != ReceiptAPIVersion {
		return &Error{Status: http.StatusAccepted, Text: "the answer is not a " + ReceiptAPIVersion}
	}
	return nil
}

var codeShape = regexp.MustCompile(`^[a-z][a-z0-9_]{0,47}$`)

// errorCode is the code of a vigil.error/v0 answer, or empty when the body is
// not one. A code outside the documented shape is not passed through.
func errorCode(answer []byte) string {
	var e struct {
		APIVersion string `json:"apiVersion"`
		Error      struct {
			Code string `json:"code"`
		} `json:"error"`
	}
	if json.Unmarshal(answer, &e) != nil || e.APIVersion != ErrorAPIVersion || !codeShape.MatchString(e.Error.Code) {
		return ""
	}
	return e.Error.Code
}

// transportError classifies a failed attempt by a fixed word, never by the
// transport's own text, which holds the address.
func transportError(err error) error {
	var ne net.Error
	switch {
	case errors.Is(err, context.DeadlineExceeded), errors.Is(err, os.ErrDeadlineExceeded), errors.As(err, &ne) && ne.Timeout():
		return &Error{Code: "timeout"}
	case errors.Is(err, context.Canceled):
		return &Error{Code: "canceled"}
	}
	return &Error{Code: "unreachable"}
}
