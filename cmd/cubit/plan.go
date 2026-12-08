package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"sync"

	"github.com/santhosh-tekuri/jsonschema/v6"
	"github.com/spf13/cobra"

	"github.com/Hedronite/cubit/internal/plan"
	"github.com/Hedronite/cubit/internal/report"
	"github.com/Hedronite/cubit/internal/scan"
	"github.com/Hedronite/cubit/schemas"
)

// maxScanBytes bounds --from-scan. A scan document is far smaller; the cap
// stops a wrong file from being read into memory.
const maxScanBytes = 16 << 20

var (
	scanSchemaOnce sync.Once
	scanSchemaVal  *jsonschema.Schema
	scanSchemaErr  error
)

func scanDocumentSchema() (*jsonschema.Schema, error) {
	scanSchemaOnce.Do(func() {
		var meta struct {
			ID string `json:"$id"`
		}
		if scanSchemaErr = json.Unmarshal(schemas.Scan, &meta); scanSchemaErr != nil {
			return
		}
		doc, err := jsonschema.UnmarshalJSON(bytes.NewReader(schemas.Scan))
		if err != nil {
			scanSchemaErr = err
			return
		}
		c := jsonschema.NewCompiler()
		if scanSchemaErr = c.AddResource(meta.ID, doc); scanSchemaErr != nil {
			return
		}
		scanSchemaVal, scanSchemaErr = c.Compile(meta.ID)
	})
	return scanSchemaVal, scanSchemaErr
}

// readScanDocument reads one bounded cubit.scan/v0 from path. The schema is the
// contract: an unknown key, a wrong type or an over-cap file is refused before
// any plan is built.
func readScanDocument(path string) (*scan.Document, error) {
	f, err := openScanFile(path)
	if err != nil {
		if scanFileSymlink(err) {
			return nil, &exitError{exitConfig, fmt.Sprintf("scan %s is a symlink; it must be the file itself", path)}
		}
		return nil, &exitError{exitConfig, fmt.Sprintf("cannot read scan %s: %s", path, errReason(err))}
	}
	defer f.Close()
	if fi, err := f.Stat(); err != nil {
		return nil, &exitError{exitConfig, fmt.Sprintf("cannot read scan %s: %s", path, errReason(err))}
	} else if !fi.Mode().IsRegular() {
		return nil, &exitError{exitConfig, fmt.Sprintf("scan %s is not a regular file", path)}
	}
	raw, err := io.ReadAll(io.LimitReader(f, maxScanBytes+1))
	if err != nil {
		return nil, &exitError{exitConfig, fmt.Sprintf("cannot read scan %s: %s", path, errReason(err))}
	}
	if len(raw) > maxScanBytes {
		return nil, &exitError{exitConfig, fmt.Sprintf("scan %s is larger than %d bytes", path, maxScanBytes)}
	}
	schema, err := scanDocumentSchema()
	if err != nil {
		return nil, &exitError{exitInternal, "the embedded scan schema failed to compile"}
	}
	inst, err := jsonschema.UnmarshalJSON(bytes.NewReader(raw))
	if err != nil {
		return nil, &exitError{exitConfig, fmt.Sprintf("scan %s is not one JSON document", path)}
	}
	if err := schema.Validate(inst); err != nil {
		return nil, &exitError{exitConfig, fmt.Sprintf("scan %s is not cubit.scan/v0: %s", path, err)}
	}
	doc, err := scan.Decode(bytes.NewReader(raw))
	if err != nil {
		return nil, &exitError{exitConfig, fmt.Sprintf("scan %s: %s", path, err)}
	}
	return doc, nil
}

func planCmd(configFile *string, stdout, stderr io.Writer) *cobra.Command {
	var fromScan string
	var asJSON bool
	c := &cobra.Command{
		Use:   "plan",
		Short: "Print a read-only reclaim plan",
		Long: `Print a read-only reclaim plan from a config or an existing scan document.

It takes exactly one source: --config FILE scans the configured roots once,
read-only, then plans; --from-scan FILE reads one cubit.scan/v0 (at most 16 MiB,
strictly validated) and plans it. The plan is cubit.plan/v0: closed-enum hints,
safe or review, never a shell command and never a path. It changes nothing on
disk. --json prints the plan alone on stdout.`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			configSet := cmd.Flag("config") != nil && cmd.Flag("config").Changed
			if configSet == (fromScan != "") {
				return usageErr("pass exactly one of --config FILE or --from-scan FILE")
			}
			var doc *scan.Document
			if fromScan != "" {
				var err error
				doc, err = readScanDocument(fromScan)
				if err != nil {
					return err
				}
			} else {
				cfg, _, err := load(*configFile, stderr, false)
				if err != nil {
					return err
				}
				spec, err := scan.FromConfig(cfg, home())
				if err != nil {
					return &exitError{exitConfig, err.Error()}
				}
				ctx, which, stop := watchSignals(context.Background())
				defer stop()
				scanned, err := scan.Scan(ctx, spec, scan.Env{})
				if err != nil {
					if sig := which(); sig != nil {
						return &exitError{exitForSignal(sig), "interrupted"}
					}
					return &exitError{exitInternal, err.Error()}
				}
				doc = scanned
			}
			p, buildErr := plan.Build(*doc)
			if buildErr != nil {
				return &exitError{exitConfig, fmt.Sprintf("cannot plan: %s", buildErr)}
			}
			if asJSON {
				b, err := p.JSON()
				if err != nil {
					return &exitError{exitInternal, err.Error()}
				}
				if _, err := stdout.Write(b); err != nil {
					return &exitError{exitInternal, "cannot write the plan"}
				}
				return nil
			}
			report.Plan(stdout, p)
			return nil
		},
	}
	c.Flags().StringVar(&fromScan, "from-scan", "", "read one `FILE` holding cubit.scan/v0 instead of scanning")
	c.Flags().BoolVar(&asJSON, "json", false, "print cubit.plan/v0 instead of the human table")
	return c
}
