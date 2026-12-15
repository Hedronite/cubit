# Configuration

Cubit reads one YAML file, `cubit.config/v0`. It is decoded strictly: an unknown key is an error, and there are no environment overrides (nothing here is a secret). The shape is fixed by [`schemas/cubit.config.v0.schema.json`](../schemas/cubit.config.v0.schema.json); [`examples/cubit.yaml`](../examples/cubit.yaml) is a complete synthetic example. The rest of this page covers what a schema cannot say.

## Top level

| Key | Default | Meaning |
|---|---|---|
| `apiVersion` | required | Must be `cubit.config/v0`. The version key is `apiVersion` in all three documents (`cubit.config/v0`, `cubit.scan/v0`, `cubit.validate/v0`); the older `schema` is an unknown key. |
| `host` | none | A slug for the `host` field of the scan document. Never read from the OS. There is no `host` label. |
| `declaration` | none | `sha256:` and 64 lowercase hex digits, or `null`. Copied verbatim into every scan document; `null` there means undeclared. |
| `scan.interval` | `5m` | Time between scans in `serve`, with 10% jitter either way. At least `30s`. |
| `scan.max_workers` | min(4, GOMAXPROCS) | Concurrent walkers. IO bound, so more is rarely better. |
| `refuse.vault` | none | A vault prefix to refuse, reported by alias only. |
| `refuse.extra` | none | More refused prefixes. They only add to [the built-in list](refuse-list.md), and are matched both as written and with symlinks resolved. |
| `roots` | required | One to 32 roots. |
| `volumes` | none | Up to 32 filesystem headroom probes: `{alias, path}`. The alias is the only name reported. |
| `memory` | none | Optional host memory collector: `{enabled, top_owners, owner_map}`. Absent or disabled emits no memory row. |
| `context` | none | Optional R6 context collector: `{dirs, counters}`, up to 32 of each. Emits only `resources[]` rows with `resource_kind: "context"` and `cubit_context_*` metrics; never a root mode. |

## Roots

Every root has an `alias` (the `root` label, a slug), a `path` (absolute, or `~/…`) and a `mode`. All roots take `max_files` (default 2,000,000) and `max_duration` (default `30s`). Both are runaway guards, not tuning knobs: they were set with wide headroom over a measured real tree (see [performance.md](performance.md#a-real-tree)). `max_files` counts directory entries read: each entry once, so a stat of it is not a second count. `max_duration` appears in the scan document as `max_duration_seconds`. The depth guard (64) and the worker limit are process-wide; the depth guard is fixed.

**Durations** use integer parts with `ms`, `s`, `m` or `h` (`30s`, `5m`, `1h30m`). Fractions (`1.5h`) and `us` or `ns` are rejected, which is stricter than Go's `time.ParseDuration`, so the decoder checks the grammar itself.

| Mode | Treats the root as | Extra keys |
|---|---|---|
| `workspace-root` | a directory whose children are workspaces: a directory holding both `Cargo.toml` and `target/` | `discovery_depth` (default 3, at most 6), `max_workspaces` (default 64, at most 256), `names`, `profiles` |
| `target-dir` | one target dir (a shared `CARGO_TARGET_DIR`, or a workspace's own), reported as a single workspace | `name` (default: the alias), `profiles` |
| `cargo-home` | `CARGO_HOME`: registry index, cache and source, git db and checkouts, `bin` | none |
| `sccache` | an sccache directory | none |
| `go-mod-cache` | a Go module cache root | none |
| `bun-cache` | a Bun cache root | none |
| `npm-cache` | an npm cache root | none |

Discovery never descends into a discovered `target/`, `.git` or `node_modules`. A workspace member with no `target/` of its own is not a workspace; the one that has it is.

A shared `CARGO_TARGET_DIR` leaves no per-workspace directory to label. Cubit reports it as one workspace named in config and never invents attribution. To keep both the shared cache and the attribution, give each workspace its own `CARGO_TARGET_DIR=$root/<name>` and point a `workspace-root` at `$root`.

The cache modes (`cargo-home`, `sccache`, `go-mod-cache`, `bun-cache`, `npm-cache`) measure one fixed cache each. They walk through the same `os.Root` containment, refuse list, foreign-device skip, hardlink dedupe and per-root caps as a workspace: none follows a symlinked area out of its root. A `go-mod-cache` root reports one `caches[]` entry of kind `go-mod-cache`, and likewise for Bun and npm. Legacy configs that use none of these modes produce byte-identical documents.

## Volumes

`volumes[]` names filesystem headroom probes, up to 32, each with an alias slug and a path. The alias is what appears in `resources[]` and the volume metrics; the path never leaves the config. `cubit validate` requires each path to exist, resolve outside every refused prefix, be a directory, and resolve to a distinct real path from every other volume; aliases must be unique. A volume never colours `overall` or any verdict: it is a data row.

## Memory

`memory` enables the host memory collector. `top_owners` is 0 to 16 (default 0); `owner_map` maps an executable basename to an owner slug. A basename key may not hold `/`, a backslash, NUL or `..`, and a value is a slug. The collector reads executable basename and numeric uid only: never `cmdline`, `argv`, `environ` or `cwd`. A process with no entry in `owner_map` is bucketed as `other`, and the basename itself is never emitted. Memory is a data row: it never colours `overall` or any verdict.

On Linux the host reading is `/proc/meminfo` (used is total minus `MemAvailable`) and `/proc/pressure/memory`; the `some avg10` percentage is `normal` under 10, `warn` under 50, otherwise `critical`, and a missing file reads `unknown`. On Darwin the reading is pure-Go sysctl (`hw.memsize`, the `vm.page_*` counters, `vm.swapusage`, `kern.memorystatus_vm_pressure_level`); no CGO is used. Compressed bytes appear only where the OS exposes them; Darwin's compressor OID is not portable, so the gauge is omitted there rather than reading zero.

Owner rows sort by bytes descending, tie by owner, with `other` last and any declared owner beyond `top_owners` folded into it. On Darwin a pid's resident size comes from the `proc_info` syscall (`PROC_PIDTASKINFO`), CGO-free and without executing anything; the executable basename is cut at the first NUL in `P_comm`. A process this user may not inspect is skipped and the attribution carries `partial`; if no process yields a resident size, the scan emits an `owners` memory row with `observed: false` and `unobservable`, never a silent empty success.

`volumes[]` reports used, total and available bytes from `statfs` only; the path is never opened. A volume that cannot be read is `observed: false` with the `unobservable` warning and no size series.

## Context

`context` is optional and has two lists, `dirs[]` and `counters[]`, at most 32 of each. Context is never a root mode: every row appears only in `resources[]` with `resource_kind: "context"` and in the `cubit_context_*` metrics. A config without `context` is byte-identical to before, and `cubit.plan/v0` is unchanged.

`dirs[]` entries are `{alias, path, limit_bytes?, max_files?, max_duration?}`. Aliases are slugs and are unique across `context.dirs` and `context.counters`. `cubit validate` requires each path to exist, resolve outside every refused prefix, be a directory, and resolve to a distinct real path from every other context directory. The collector measures a declared directory stat-only: it opens directories through `os.Root`, lstat's every entry, counts allocated blocks (`st_blocks * 512`), never follows a symlink and never opens a regular file. A refused subtree is skipped, and a directory at the depth guard (64) is counted but not descended into, making the row `partial`; a cap (`max_files`, default 2,000,000; `max_duration`, default 30s and must be under `scan.interval`) or scan cancellation makes it `truncated`; a directory that cannot be listed is `observed: false` with `unobservable`. `limit_bytes` is reported as the row's `limit` and as `cubit_context_dir_limit_bytes`; without it no limit series is emitted.

`counters[]` entries are `{alias, path, limit_tokens?, stale_after?}`. A counter file is a small closed JSON document validated against [`schemas/cubit.context-counters.v0.schema.json`](../schemas/cubit.context-counters.v0.schema.json): `apiVersion: cubit.context-counters/v0`, non-negative integers `used_tokens`, `limit_tokens` and `active_sessions`, and an optional RFC 3339 UTC `updated_at` trailing `Z`. There are no other fields and no free-form strings: no seat or session names, paths, API calls or credentials. `cubit validate` requires a regular file (not a symlink), outside every refused prefix and with a distinct real path. At scan time the file is opened once with `O_RDONLY|O_NOFOLLOW|O_NONBLOCK` on unix, the opened descriptor must be a regular file, the read is capped at 64 KiB, and a symlink, FIFO, directory, oversize, malformed or refused file reads `observed: false` with `unobservable`. `updated_at` older than `stale_after` (default `10m`) is stale and unobservable; a file without `updated_at` is never stale. `limit_tokens` overrides the file's `limit_tokens` in `resources[]` and metrics. Counter `used` and `limit` are token counts, not bytes.

Configured volumes, enabled memory and configured context add `resources[]` to `cubit.scan/v0` and their metrics, sorted by `resource_kind`, `subject`, `owner`. A config with none of them omits `resources` entirely, so a legacy document and its metric set are unchanged.

## Workspace labels

The `workspace` label is, in order:

1. the slug declared for it in `names`, keyed by its relative path under the root as it is on disk;
2. otherwise the relative path under the root, lowercased, with every character outside `[a-z0-9._-]` (other than the `/` between components) replaced by `_`, at most 64 bytes;
3. if two paths fold to the same string, each later one gets `_<first 8 hex of its sha256>` appended, so the result is deterministic.

`names` keys are matched against the relative path exactly as it is on disk (no case folding, no Unicode normalization). A key may not hold `.` or `..` components, a leading or trailing `/`, a backslash or NUL. A key that matches no workspace is not an error, since the tree can change: the scan reports it as an `unmatched_name` warning.

When a root has more workspaces than `max_workspaces`, the largest by bytes are labelled, ties broken by name. The rest are counted in `cubit_workspaces_unlabeled` and `cubit_workspaces_unlabeled_bytes`. A workspace can move in or out of the labelled set as sizes change. There is no `other` workspace. A target dir reached twice is counted once, for the first root in alias order, and is settled before this selection.

## What `cubit validate` checks

Beyond the schema, and all at once rather than stopping at the first error, each naming the root alias and line:

- duplicate aliases;
- nested or overlapping roots;
- a root, or a discovery root, inside a refused prefix (an error);
- a refused prefix inside a root (an info line, since it is legal);
- two roots that resolve to the same real path;
- two `names` entries that declare the same slug, or a declared slug equal to a derived label;
- a volume alias used twice, a volume path that is missing, not a directory, inside a refused prefix, or shared by two aliases' real path;
- a context alias used twice across `context.dirs` and `context.counters`, a context directory path that is missing or not a directory, a context counter that is missing, a symlink or not a regular file, any context path inside a refused prefix or shared by two entries' real path, or a context directory's `max_duration` at or above `scan.interval`;
- `scan.interval` under 30s, or a root's `max_duration` at or above it;
- a `workspace-root` whose top level looks like a target dir (`debug/` or `release/` present): a warning that suggests `mode: target-dir`. `mode` is always required; Cubit never guesses it. A scan that finds no workspaces under a `workspace-root` reports a `no_workspaces` warning for the same reason.

`validate` also prints each root's resolved mode, so the operator sees what Cubit will do.

## Finding codes

Every finding `validate` or `scan` reports carries a stable `code`, shown in `cubit validate --json` with the `severity`, `file`, `line`, `field`, `message`, `excerpt` and `fix`. A finding's wording may improve; its code does not change, and a new code is a contract change. Errors are listed first, then warnings, then info, each by line. A message names the field and a refused location only by its class (`builtin` or `config`), never by path.

| Code | Severity | Meaning |
|---|---|---|
| `yaml_syntax` | error | The file is not valid YAML. |
| `file_shape` | error | Empty, over 1 MiB, more than one document, an anchor or alias, or a non-string key. |
| `bad_api_version` | error | `apiVersion` is not `cubit.config/v0`. |
| `missing_key` | error | A required key is absent (`apiVersion`, `roots`, a root's `alias`, `path` or `mode`). |
| `unknown_key` | error | A key that belongs nowhere here. The fix names the nearest real key, or where the key lives. |
| `key_for_mode` | error | A real key, but for another root mode (`discovery_depth` on a `target-dir`). |
| `slug_pattern` | error | An alias, `host` or slug outside the grammar. The fix suggests one. |
| `path_relative` | error | A path that is not absolute or `~/…`. |
| `bad_duration` | error | A duration outside the grammar. |
| `bad_enum` | error | `mode` is not one of the seven. The fix names the closest. |
| `out_of_range` | error | A number or list outside its limits. |
| `names_key` | error | A `names` key that is not a usable relative path. |
| `wrong_type` | error | A value of the wrong type. |
| `invalid_value` | error | Anything else the schema rejects. |
| `duplicate_alias` | error | Two roots, or two context entries, share an alias. |
| `overlapping_roots` | error | One root lies inside another. |
| `same_real_path` | error | Two roots, volumes or context entries resolve to one path. |
| `refused_root` | error | A root or context path, or the place it resolves to, is inside a refused prefix. |
| `path_invalid` | error | A path with a `.` or `..` part, or `~/` with no home. Also applies to context paths. |
| `not_a_directory` | error | A root or context directory that is a file. |
| `interval_floor` | error | `scan.interval` under 30s. |
| `duration_ge_interval` | error | A root's or context directory's `max_duration` at or above `scan.interval`. |
| `duplicate_slug` | error | Two `names` entries declare one slug, or a declared slug equals a derived label. |
| `home_unknown` | error | A `~/` refuse entry and no home directory. |
| `volume_missing` | error | A volume's path does not exist now. |
| `owner_map_key` | error | A `memory.owner_map` key with `/`, a backslash, NUL or `..`, or outside 1–255 characters. |
| `context_file` | error | A context counter path that is a symlink or not a regular file. |
| `context_missing` | warning | A context directory or counter path that does not exist now. A scan reports it unobservable. |
| `context_unreadable` | warning | A context path that cannot be resolved or inspected now. |
| `root_missing` | warning | A root's path does not exist now. A scan reports `root_missing`. |
| `root_unreadable` | warning | A root's path cannot be resolved now. |
| `root_is_workspace` | warning | A `workspace-root` that is itself a Cargo workspace (holds `Cargo.toml` and `target/`): it measures the workspaces below it, so it finds none. Point a `target-dir` root at its `target/`. |
| `looks_like_target` | warning | A `workspace-root` holding `debug/` or `release/` at the top. |
| `refused_inside` | info | A refused prefix lies inside a root. Legal: it is skipped and counted. |
| `mode_echo` | info | The root's resolved mode, one line per root. |

## Planning

`cubit plan` derives a read-only `cubit.plan/v0` from a scan, either by scanning
the config once or from `--from-scan`. It never changes a file. Caches are
`safe`; workspace targets and incremental profiles are `review`. Hints are a
closed enum from [`schemas/cubit.plan.v0.schema.json`](../schemas/cubit.plan.v0.schema.json):
`cache_reclaimable`, `target_reclaimable`, `incremental_reclaimable` and
`workspace_review`. It emits no shell command and no path, and it writes no
metric.

## Measuring notes

- **Hardlinks** are counted once per workspace (or cache area), not across them. A file hardlinked into two workspaces counts in both, so a root can total more than `du -s` of the same directories. The reason is determinism: one unit is walked by one goroutine in name order, so which workspace owns a link never depends on timing. A unit's hardlink set holds about a million entries; beyond that, later hardlinks are counted and reported as `dedupe_overflow`.
- **A partial scan is not reproducible.** When a cap trips, which workspaces finished first depends on scheduling, so two partial scans of one tree can differ. Only a complete scan is deterministic. The numbers of a partial scan are lower bounds, nothing more.
- **`max_files` bounds entries read, not syscalls.** `max_duration` is the bound on wall time and so on syscalls. Workspace discovery and the measurement of the workspaces it finds share one `max_files` budget, so a `workspace-root` measures with what discovery left. `max_duration` is checked between entries: a hung filesystem can hold one directory read past it, so the cap bounds responsiveness, not a stalled mount. Alert on `cubit_scan_duration_seconds` for that.
- **`workspaces_found` counts the workspaces that were measured.** One that was found but could not be measured (removed, swapped, refused) or that duplicates an earlier target is in `skipped[]`, not in the count.
- **A symlinked `target/`** is followed through every hop that stays inside its root, with the refuse list checked on each hop (up to 40 hops). One that leaves the root, is absolute, loops, or lands on a refused path is skipped as `symlink_escape`, `symlink_loop` or `refused`. To measure a shared target that workspaces link to from outside their root, give it its own `target-dir` root.
- **A symlinked cache area** under `cargo-home` (for example `registry/cache` linked to another disk) is not followed. It reads zero and counts as `symlink_escape`. Point a `target-dir`-style root at the real location instead. The same applies to a symlinked cache root in any cache mode.
- **Names case.** The refuse list folds case with Unicode lowercasing and does not normalize Unicode; an APFS volume that matches names by normalization could still show a spelling the list does not.
