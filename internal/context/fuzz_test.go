package context

import (
	"testing"
)

// FuzzContextCounters drives the closed counter-schema validator and strict
// decoder with arbitrary bytes. An accepted document may hold only the closed
// non-negative fields and an optional UTC timestamp.
func FuzzContextCounters(f *testing.F) {
	f.Add([]byte(`{"apiVersion":"cubit.context-counters/v0","used_tokens":1,"limit_tokens":2,"active_sessions":0}`))
	f.Add([]byte(`{"apiVersion":"cubit.context-counters/v0","used_tokens":0,"limit_tokens":0,"active_sessions":0,"updated_at":"2026-01-15T12:00:00Z"}`))
	f.Add([]byte(`{"apiVersion":"cubit.context-counters/v0","used_tokens":1,"limit_tokens":2,"active_sessions":0,"seat":"x"}`))
	f.Add([]byte(`{`))
	f.Fuzz(func(t *testing.T, data []byte) {
		doc, err := parseCounter(data)
		if err != nil {
			return
		}
		if doc.APIVersion != CounterAPIVersion {
			t.Fatalf("accepted apiVersion %q", doc.APIVersion)
		}
		if doc.UsedTokens < 0 || doc.LimitTokens < 0 || doc.ActiveSessions < 0 {
			t.Fatalf("accepted negative counters: %+v", doc)
		}
		if doc.UpdatedAt != "" {
			if _, err := parseUpdatedAt(doc.UpdatedAt); err != nil {
				t.Fatalf("accepted bad updated_at %q: %v", doc.UpdatedAt, err)
			}
		}
	})
}
