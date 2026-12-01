package main

import (
	"fmt"
	"io"

	"github.com/Hedronite/cubit/internal/push"
	"github.com/Hedronite/cubit/internal/scan"
	"github.com/Hedronite/cubit/internal/textfile"
)

// scanSetup is what one scan needs before it starts: the spec, the optional push
// client and the optional textfile writer.
type scanSetup struct {
	spec     scan.Spec
	pusher   *push.Client
	textfile *textfile.Writer
}

// prepareScan checks the flags, loads the config and prepares the outputs. It
// runs before anything is scanned, so a bad push or textfile setting scans
// nothing.
func prepareScan(configFile string, stderr io.Writer, validFor int, textfileDir, pushURL, tokenFile string) (scanSetup, error) {
	if validFor < 1 {
		return scanSetup{}, usageErr("--valid-for must be a whole number of seconds, at least 1")
	}
	cfg, _, err := load(configFile, stderr, false)
	if err != nil {
		return scanSetup{}, err
	}
	spec, err := scan.FromConfig(cfg, home())
	if err != nil {
		return scanSetup{}, &exitError{exitConfig, err.Error()}
	}
	spec.ValidFor = validFor
	pusher, err := pushClient(pushURL, tokenFile, spec.Host, exitConfig)
	if err != nil {
		return scanSetup{}, err
	}
	tw, err := openTextfile(textfileDir, spec, exitConfig)
	if err != nil {
		return scanSetup{}, err
	}
	textfileWarnings(stderr, textfileDir, tw)
	return scanSetup{spec: spec, pusher: pusher, textfile: tw}, nil
}

// writeScanTextfile writes one scan's textfile and reports a failure on stderr
// first, so the document on stdout stays whole.
func writeScanTextfile(tw *textfile.Writer, spec scan.Spec, doc *scan.Document, dir string, stderr io.Writer) bool {
	if tw == nil {
		return false
	}
	body, err := oneShotMetrics(spec, doc)
	if err == nil {
		err = tw.Write(body)
	}
	if err != nil {
		fmt.Fprintf(stderr, "cubit: %s\n", writeFailure(dir, err))
		return true
	}
	return false
}
