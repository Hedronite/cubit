//go:build unix

package push

import (
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"
)

// TestAFIFOTokenIsRefusedPromptly: opening a FIFO read-only without O_NONBLOCK
// waits for a writer. The opener must not block, and the descriptor check must
// refuse it as a non-regular file.
func TestAFIFOTokenIsRefusedPromptly(t *testing.T) {
	path := filepath.Join(t.TempDir(), "fifo")
	if err := syscall.Mkfifo(path, 0o600); err != nil {
		t.Skipf("mkfifo: %v", err)
	}
	done := make(chan error, 1)
	go func() {
		_, err := New("http://127.0.0.1:1", path)
		done <- err
	}()
	select {
	case err := <-done:
		if err == nil || !strings.Contains(err.Error(), "not a regular file") {
			t.Fatalf("got %v, want the non-regular refusal", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("a FIFO token file hung the open")
	}
}
