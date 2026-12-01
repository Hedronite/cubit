package push

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

// TestThePackageNeverReadsTheEnvironment: the token comes from the file only.
// A source guard, so a future env lookup fails here rather than passing a review.
func TestThePackageNeverReadsTheEnvironment(t *testing.T) {
	files, err := filepath.Glob("*.go")
	if err != nil {
		t.Fatal(err)
	}
	pattern := regexp.MustCompile(`\b(os|syscall)\.(Getenv|LookupEnv|Environ)\b`)
	for _, file := range files {
		if strings.HasSuffix(file, "_test.go") {
			continue
		}
		body, err := os.ReadFile(file)
		if err != nil {
			t.Fatal(err)
		}
		if pattern.Match(body) {
			t.Errorf("%s reads the environment; the token comes from its file", file)
		}
	}
}
