package main

import (
	"context"
	"fmt"
	"io"
	"log/slog"

	"github.com/Hedronite/cubit/internal/push"
	"github.com/Hedronite/cubit/internal/report"
	"github.com/Hedronite/cubit/internal/scan"
	"github.com/Hedronite/cubit/internal/serve"
)

// pushAfterScan returns the hook `serve` runs after every scan: the document
// goes to Vigil once, with the bytes `cubit scan --json` prints. A failure is
// one log line with the status and Vigil's code, never the token, and scanning
// continues: Vigil keeps the last document it accepted, and the next scan
// pushes again.
func pushAfterScan(ctx context.Context, c *push.Client, log *slog.Logger) func(*scan.Document) {
	failed := false
	return func(doc *scan.Document) {
		body, err := doc.JSON()
		if err == nil {
			err = c.Push(ctx, body)
		}
		switch {
		case err != nil && !failed:
			log.Error("push failed; scanning continues", "detail", err.Error(),
				"hint", "check --push and --token-file; Vigil keeps the last document it accepted")
			failed = true
		case err == nil && failed:
			log.Info("push recovered")
			failed = false
		}
	}
}

// pushClient checks that the two flags are given together and builds the
// client, with the exit code the caller chose for a bad URL or token file. No
// URL means no client and no change in behaviour.
func pushClient(pushURL, tokenFile, host string, code int) (*push.Client, error) {
	if (pushURL == "") != (tokenFile == "") {
		return nil, usageErr("--push and --token-file go together: give both, or neither")
	}
	if pushURL == "" {
		return nil, nil
	}
	c, err := push.New(pushURL, tokenFile)
	if err != nil {
		return nil, &exitError{code, err.Error()}
	}
	if err := push.CheckHost(host); err != nil {
		return nil, &exitError{code, err.Error()}
	}
	return c, nil
}

// attachPush hooks the push into serve's scan loop.
func attachPush(o *serve.Options, ctx context.Context, c *push.Client, log *slog.Logger) {
	if c == nil {
		return
	}
	o.OnScan = pushAfterScan(ctx, c, log)
}

// finishScan writes the result, pushes it when asked, and resolves the exit
// code: a failed push (8) outranks a failed textfile write (7), which outranks
// the scan's own 0 to 2. The push is the last step, after every other output.
func finishScan(ctx context.Context, stdout, stderr io.Writer, doc *scan.Document, asJSON bool, configName string, pusher *push.Client, writeFailed bool) (int, error) {
	var body []byte
	if asJSON || pusher != nil {
		b, err := doc.JSON()
		if err != nil {
			return 0, err
		}
		body = b
	}
	if asJSON {
		_, _ = stdout.Write(body)
	} else {
		report.Table(stdout, doc, configName)
	}
	if pusher != nil {
		if err := pusher.Push(ctx, body); err != nil {
			fmt.Fprintf(stderr, "cubit: %s; the scan result is still valid and printed on stdout\n", err)
			return exitPush, nil
		}
	}
	if writeFailed {
		return exitTextfile, nil
	}
	return doc.ExitCode(), nil
}
