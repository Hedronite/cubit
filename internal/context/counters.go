package context

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"path/filepath"
	"sync"
	"time"

	"github.com/santhosh-tekuri/jsonschema/v6"

	"github.com/Hedronite/cubit/internal/contain"
	"github.com/Hedronite/cubit/schemas"
)

// CounterAPIVersion is the only apiVersion a counter file may carry.
const CounterAPIVersion = "cubit.context-counters/v0"

// counterDoc is the closed shape of schemas/cubit.context-counters.v0.schema.json.
type counterDoc struct {
	APIVersion     string `json:"apiVersion"`
	UsedTokens     int64  `json:"used_tokens"`
	LimitTokens    int64  `json:"limit_tokens"`
	ActiveSessions int64  `json:"active_sessions"`
	UpdatedAt      string `json:"updated_at,omitempty"`
}

var (
	counterSchemaOnce sync.Once
	counterSchemaVal  *jsonschema.Schema
	counterSchemaErr  error
)

func counterSchema() (*jsonschema.Schema, error) {
	counterSchemaOnce.Do(func() {
		var meta struct {
			ID string `json:"$id"`
		}
		if counterSchemaErr = json.Unmarshal(schemas.Counters, &meta); counterSchemaErr != nil {
			return
		}
		doc, err := jsonschema.UnmarshalJSON(bytes.NewReader(schemas.Counters))
		if err != nil {
			counterSchemaErr = err
			return
		}
		c := jsonschema.NewCompiler()
		if counterSchemaErr = c.AddResource(meta.ID, doc); counterSchemaErr != nil {
			return
		}
		counterSchemaVal, counterSchemaErr = c.Compile(meta.ID)
	})
	return counterSchemaVal, counterSchemaErr
}

// parseCounter validates raw bytes against the embedded closed schema, then
// decodes strictly (unknown fields and trailing data are errors). Only the
// closed shape is accepted: no free-form string can survive.
func parseCounter(data []byte) (counterDoc, error) {
	var doc counterDoc
	s, err := counterSchema()
	if err != nil {
		return doc, err
	}
	inst, err := jsonschema.UnmarshalJSON(bytes.NewReader(data))
	if err != nil {
		return doc, err
	}
	if err := s.Validate(inst); err != nil {
		return doc, err
	}
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&doc); err != nil {
		return counterDoc{}, err
	}
	if _, err := dec.Token(); !errors.Is(err, io.EOF) {
		return counterDoc{}, io.ErrUnexpectedEOF
	}
	if doc.APIVersion != CounterAPIVersion {
		return counterDoc{}, fmt.Errorf("unexpected apiVersion %q", doc.APIVersion)
	}
	if doc.UpdatedAt != "" {
		if _, err := parseUpdatedAt(doc.UpdatedAt); err != nil {
			return counterDoc{}, err
		}
	}
	return doc, nil
}

func parseUpdatedAt(s string) (time.Time, error) {
	t, err := time.Parse(time.RFC3339Nano, s)
	if err != nil {
		return time.Time{}, err
	}
	if t.Location() != time.UTC {
		return time.Time{}, errors.New("updated_at must be UTC")
	}
	return t, nil
}

func unobservableCounter(u CounterUsage) CounterUsage {
	u.Used = 0
	u.ActiveSessions = 0
	u.Observed = false
	u.Warnings = []string{"unobservable"}
	return u
}

func measureCounter(spec CounterSpec, opts Options) CounterUsage {
	u := CounterUsage{Alias: spec.Alias, Limit: spec.LimitTokens}
	if spec.Path == "" || !filepath.IsAbs(spec.Path) {
		return unobservableCounter(u)
	}
	clean := filepath.Clean(spec.Path)
	ref := opts.refuser()
	if _, bad := ref.Inside(contain.Components(clean)); bad {
		return unobservableCounter(u)
	}
	realParent, err := contain.ResolvePath(filepath.Dir(clean), ref)
	if err != nil {
		return unobservableCounter(u)
	}
	real := filepath.Join(realParent, filepath.Base(clean))
	if _, bad := ref.Inside(contain.Components(real)); bad {
		return unobservableCounter(u)
	}
	f, err := openCounter(real)
	if err != nil {
		return unobservableCounter(u)
	}
	defer func() { _ = f.Close() }()
	fi, err := f.Stat()
	if err != nil || !fi.Mode().IsRegular() {
		return unobservableCounter(u)
	}
	if fi.Size() > MaxCounterBytes {
		return unobservableCounter(u)
	}
	data, err := io.ReadAll(io.LimitReader(f, MaxCounterBytes+1))
	if err != nil || len(data) > MaxCounterBytes {
		return unobservableCounter(u)
	}
	doc, err := parseCounter(data)
	if err != nil {
		return unobservableCounter(u)
	}
	if doc.UpdatedAt != "" && spec.StaleAfter > 0 {
		updated, err := parseUpdatedAt(doc.UpdatedAt)
		if err != nil {
			return unobservableCounter(u)
		}
		if opts.now()().Sub(updated) > spec.StaleAfter {
			return unobservableCounter(u)
		}
	}
	u.Used = doc.UsedTokens
	u.ActiveSessions = doc.ActiveSessions
	if spec.LimitTokens > 0 {
		u.Limit = spec.LimitTokens
	} else {
		u.Limit = doc.LimitTokens
	}
	u.Observed = true
	u.Warnings = []string{}
	return u
}
