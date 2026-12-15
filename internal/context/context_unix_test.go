//go:build unix

package context

import (
	"os"
	"path/filepath"
	"syscall"
	"testing"
	"time"
)

func TestContextDirFIFOIsNotOpened(t *testing.T) {
	dir := t.TempDir()
	if err := syscall.Mkfifo(filepath.Join(dir, "pipe"), 0o600); err != nil {
		t.Skipf("mkfifo: %v", err)
	}
	done := make(chan DirUsage, 1)
	go func() {
		done <- measureOne(t, DirSpec{Alias: "notes", Path: dir, MaxFiles: 100000, MaxDuration: time.Minute}, opts(t))
	}()
	select {
	case u := <-done:
		if !u.Observed {
			t.Fatalf("fifo dir: %+v", u)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("a FIFO inside a context dir hung the measurement")
	}
}

func TestCounterSymlinkAndFIFORefused(t *testing.T) {
	dir := t.TempDir()
	body := `{"apiVersion":"cubit.context-counters/v0","used_tokens":1,"limit_tokens":2,"active_sessions":0}`
	target := writeCounter(t, dir, "target.json", body)
	link := filepath.Join(dir, "link.json")
	if err := os.Symlink(target, link); err != nil {
		t.Fatal(err)
	}
	u := measureCounterOne(t, CounterSpec{Alias: "harness", Path: link}, opts(t))
	if u.Observed || len(u.Warnings) != 1 || u.Warnings[0] != "unobservable" {
		t.Fatalf("symlink counter: %+v", u)
	}

	fifo := filepath.Join(dir, "pipe")
	if err := syscall.Mkfifo(fifo, 0o600); err != nil {
		t.Skipf("mkfifo: %v", err)
	}
	done := make(chan CounterUsage, 1)
	go func() {
		done <- measureCounterOne(t, CounterSpec{Alias: "harness", Path: fifo}, opts(t))
	}()
	select {
	case u := <-done:
		if u.Observed || len(u.Warnings) != 1 || u.Warnings[0] != "unobservable" {
			t.Fatalf("fifo counter: %+v", u)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("a FIFO counter file hung the open")
	}
}
