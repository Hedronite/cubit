// Package schemas embeds the JSON Schemas that are the contract of record, so
// the binary validates against exactly the files in this directory.
package schemas

import _ "embed"

// Config is schemas/cubit.config.v0.schema.json.
//
//go:embed cubit.config.v0.schema.json
var Config []byte

// Scan is schemas/cubit.scan.v0.schema.json.
//
//go:embed cubit.scan.v0.schema.json
var Scan []byte

// Plan is schemas/cubit.plan.v0.schema.json.
//
//go:embed cubit.plan.v0.schema.json
var Plan []byte

// Validate is schemas/cubit.validate.v0.schema.json.
//
//go:embed cubit.validate.v0.schema.json
var Validate []byte

// Counters is schemas/cubit.context-counters.v0.schema.json.
//
//go:embed cubit.context-counters.v0.schema.json
var Counters []byte
