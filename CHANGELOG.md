# Changelog

All notable changes to Cubit. The format follows [Keep a Changelog](https://keepachangelog.com/en/1.1.0/), and versions follow [Semantic Versioning](https://semver.org/). Before 1.0 the three document contracts (`cubit.config/v0`, `cubit.scan/v0`, `cubit.validate/v0`) and the metric names change only by addition.

## v0.3.0

This release adds the Wave B2 R6 context collector: stat-only context directories and harness-written counter files, exposed through `cubit_context_*` metrics. Legacy configs without a `context` block keep their document and metric set unchanged, and `cubit.plan/v0` is unchanged.

### Added

- `cubit.config/v0`: optional top-level `context` block with `dirs[]` (up to 32) and `counters[]` (up to 32), unique slugs across both, optional `limit_bytes`, `limit_tokens`, `max_files`, `max_duration` and `stale_after`. Context is never a root mode.
- `cubit.scan/v0`: `resources[]` rows with `resource_kind: "context"`. A legacy config without `volumes`, `memory` or `context` omits `resources` and keeps its document and metric set byte-identical; `cubit.plan/v0` is unchanged.
- `schemas/cubit.context-counters.v0.schema.json`: the embedded closed schema for harness-written counter files (`apiVersion: cubit.context-counters/v0`, non-negative integers `used_tokens`, `limit_tokens`, `active_sessions`, optional RFC 3339 UTC `updated_at`) with zero free-form strings.
- `internal/context`: a stat-only bounded directory collector (no symlink following, zero `open(2)` on regular files, `partial`/`truncated`/`unobservable` warnings) and a counter reader that opens once with `O_RDONLY|O_NOFOLLOW|O_NONBLOCK` on unix, checks the descriptor is regular, caps the read at 64 KiB, and validates against the embedded schema. Refused, malformed or stale counters read `observed: false` with `unobservable`.
- `cubit_context_*` metrics for context directories and counters, the `b2-context` Vigil oracle pair, and `FuzzContextCounters` in the CI fuzz matrix.

## v0.2.0

This release adds the Wave B1 collectors and the read-only plan. Legacy configs without the new cache modes, volumes or memory keep their document and metric set unchanged.

### Added

- `cubit.config/v0`: cache modes `go-mod-cache`, `bun-cache` and `npm-cache`; optional `volumes[]` headroom probes; optional `memory` with `top_owners` and a declared `owner_map`.
- `cubit.scan/v0`: the three cache kinds and optional `resources[]` for configured volumes and host memory. A legacy config without them keeps its document and metric set unchanged.
- `cubit plan [--config FILE | --from-scan FILE] [--json]`: a read-only `cubit.plan/v0` with closed-enum hints, `safe` caches and `review` targets. It emits no shell command, no path and no metric, and changes nothing on disk.
- `internal/plan`, `internal/volume` and `internal/memory` collectors, including CGO-free Darwin host-memory and process readers.

### Changed

- The embedded schema set gains `cubit.plan.v0`; `examples/plan.json` and the plan help/table goldens document it.
- `docs/{cli,config,metrics,vigil}.md` describe the B1 cache modes, resources and plan.

## v0.1.2

This release adds the push client for Vigil. Cubit's own documents are unchanged: `cubit.scan/v0` is the same as in v0.1.1.

### Added

- `cubit scan --push URL --token-file FILE` and `cubit serve --push URL --token-file FILE`: push the `cubit.scan/v0` document, byte-identical to `cubit scan --json`, to Vigil's `POST /v0/testimony/cubit` with `Authorization: Bearer`. `scan` pushes once after the scan, after every other output is written, and exits 8 if the push fails; `serve` pushes after every scan, logs a failure without the token, and keeps scanning.
- The push client takes its token only from a regular file of mode 0600 or tighter, and only from http or https URLs with no user information, query or fragment. It follows no redirect, makes one attempt with a 10 s deadline, and reads at most 64 KiB of the answer. A 202 carrying a `vigil.receipt/v0` is success; any other answer is an error naming the status and Vigil's `vigil.error/v0` code.
- `testdata/vigil/<case>/{scan.json,block.json}`: the Vigil `cubit{}` oracle, one host entry per case (`full`, `partial`, `failed-root`, `unobserved`, `top-cut`, `workspace-dropped`, `caches`). A test projects every `scan.json` with a reference projection, compares it with its `block.json`, and validates every `scan.json` as `cubit.scan/v0`.

### Changed

- `docs/vigil.md` is rewritten for push: the transport, the block and its unobserved forms, the fields that never leave Cubit (paths, caps, `valid_for`, `declaration`, workspaces that fail the label pattern, IPv4 addresses and tailnet names). Prometheus is an optional sink; the textfile writer, `/metrics` and the example alert rules are unchanged.

- The Vigil projection drops a workspace label when any `/`-separated segment is shaped like an IPv4 address or ends in `.ts.net`, not only when the whole label does. The reference projection, `docs/vigil.md` and a new oracle pair, `testdata/vigil/workspace-segment`, carry the rule; the earlier pairs are unchanged. Cubit's own output (`--json`, `--push`, `--textfile-dir`, `/metrics`) is unchanged.

### Removed

- The PromQL mapping, its fixture (`testdata/vigil/queries.test.yml`) and the mapping tests: Vigil no longer asks Prometheus for `cubit_*`. The old hand-built block fixture `testdata/vigil/cubit-block.json` goes with them, replaced by the oracle pairs under `testdata/vigil/<case>/`.

## v0.1.1

A consumer that validates documents against a pinned copy of the schemas must refresh it before taking this release: the scan document has new fields.

### Added

- The scan document carries `observed`, `valid_for` (`cubit scan --valid-for SECONDS`, default 1800; `serve` uses twice `scan.interval`) and `declaration`. The config takes an optional `declaration: sha256:<64 hex>` or `null`.

### Fixed

- A refuse entry spelled through a symlink (`/tmp` on macOS, a linked home directory, a linked parent) did not match the real path the walk reads, so the refused subtree was measured. Entries are now matched both as written and resolved. To learn where an entry leads, Cubit reads the links along it when the config is loaded; it still never opens a refused path.
- A cancelled scan was noticed only every 256 entries, so a tree of small directories ran to the end. Cancel is now checked before every entry and directory.

### Changed

- Because refuse entries are now resolved, a root that sits where a refused symlink leads is refused where it was accepted before; `cubit validate` says so. `serve` resolves links once, at startup: restart it after re-pointing one.

## v0.1.0

The first release. Cubit measures Cargo disk use on build hosts and exports it as Prometheus metrics. It measures; it never cleans.

### Added

- `cubit scan`: walk the configured roots once and print a table, or the `cubit.scan/v0` document with `--json`. Exit 0 when every root is complete, 1 when some are partial or failed, 2 when none gave a usable result, 3 and up when it could not run.
- `cubit validate`: check a config against `cubit.config/v0` and say what is wrong with the file, line and fix. `--json` prints `cubit.validate/v0`.
- `cubit serve`: scan on an interval and serve the last finished scan at `/metrics`, with a liveness-only `/healthz`. It binds loopback unless `--unsafe-listen` is given, never walks on a scrape, and keeps a failed root's last good values.
- `--textfile-dir`: write `cubit.prom` atomically for node_exporter's textfile collector, from `serve` or a one-shot `scan` (gauges only).
- Four root modes: `workspace-root`, `target-dir`, `cargo-home` and `sccache`, with per-workspace and per-profile byte gauges, hardlink de-duplication and caps on files and wall time. A capped or partly unreadable scan is reported as partial, a lower bound.
- Containment: every root is opened with `os.Root`, symlinks are never followed, and a built-in refuse list of 41 credential and vault locations (plus the operator's own) is checked before any path is opened.
- The metric set in `docs/metrics.md`, including `cubit_root_info{root,mode}`, and example Prometheus rules for `serve` and for cron mode (warning severity only).
- `docs/vigil.md`: which metric and PromQL fills each field Vigil shows, with a fixture and tests.
- JSON Schemas for the three documents under `schemas/`. Every document carries its version in `apiVersion`.
- Defaults checked against a real tree: `max_files` 2,000,000 and `max_duration` 30s hold with wide headroom (see `docs/performance.md`).
- Release tooling: `scripts/release.sh` builds deterministic archives for darwin and linux on amd64 and arm64, with a `SHA256SUMS` file; the release workflow adds a CycloneDX SBOM per binary and GitHub build-provenance attestations.

### Security

- No authentication on `/metrics`; keep the listener private. See [SECURITY.md](SECURITY.md).
