# Metrics

Everything Cubit exports, from `cubit serve` at `/metrics` and from `--textfile-dir` as `cubit.prom`. Values are base units: bytes and seconds. There are no percentages, no MiB, and no severity.

Every value is rendered from the same scan result that `cubit scan --json` prints (see [`schemas/cubit.scan.v0.schema.json`](../schemas/cubit.scan.v0.schema.json)), so a person, Prometheus and a script read the same numbers. The table below is parsed by the contract tests; keep the first column in backticks.

| Metric | Type | Labels | Emitted for | Meaning |
|---|---|---|---|---|
| `cubit_workspace_target_bytes` | gauge | `root`, `workspace` | `workspace-root`, `target-dir` | Allocated bytes under one workspace's `target/`. |
| `cubit_workspace_profile_bytes` | gauge | `root`, `workspace`, `profile` | `workspace-root`, `target-dir` | The same bytes split by profile. The five profiles sum to the workspace value. Omitted when the root sets `profiles: false`. |
| `cubit_root_bytes` | gauge | `root` | every mode | All measured bytes in the root. Workspace modes: the labelled workspaces plus `cubit_workspaces_unlabeled_bytes`. Cache modes: the sum of `cubit_cache_bytes`. Source trees and skipped subtrees are counted nowhere. |
| `cubit_root_info` | gauge | `root`, `mode` | every mode | Always 1. Carries the root's mode as a label, the one thing no other series says, the same idiom as `cubit_build_info`. Present from the root's first finished scan, failed or not, so a never-measured root still reads as the mode it was configured with. |
| `cubit_cache_bytes` | gauge | `root`, `kind` | `cargo-home`, `sccache`, `go-mod-cache`, `bun-cache`, `npm-cache` | Allocated bytes of one fixed cache area. |
| `cubit_volume_used_bytes` | gauge | `volume` | configured volumes | Used bytes of one volume. The volume is a config alias; no path ever appears. |
| `cubit_volume_limit_bytes` | gauge | `volume` | configured volumes | Total bytes of one volume. |
| `cubit_volume_available_bytes` | gauge | `volume` | configured volumes | Bytes available to an unprivileged writer on one volume. |
| `cubit_memory_total_bytes` | gauge | — | configured memory | Host memory total. |
| `cubit_memory_used_bytes` | gauge | — | configured memory | Host memory in use. |
| `cubit_memory_available_bytes` | gauge | — | configured memory | Host memory available. |
| `cubit_memory_swap_total_bytes` | gauge | — | configured memory | Host swap total. |
| `cubit_memory_swap_used_bytes` | gauge | — | configured memory | Host swap in use. |
| `cubit_memory_compressed_bytes` | gauge | — | configured memory where the OS reports it | Bytes held by the OS compressor; omitted when the platform exposes no count. |
| `cubit_memory_pressure` | gauge | `level` | configured memory | One series for the current level reads 1. |
| `cubit_memory_owner_used_bytes` | gauge | `owner` | configured memory with `top_owners` | Resident bytes attributed to one declared owner, `other` included. |
| `cubit_context_dir_used_bytes` | gauge | `context` | observed context directories | Allocated bytes of one configured context directory, measured stat-only. |
| `cubit_context_dir_limit_bytes` | gauge | `context` | context directories with `limit_bytes` | The configured byte limit of one context directory. Omitted when no limit is configured. |
| `cubit_context_counter_used_tokens` | gauge | `context` | observed context counters | Tokens used according to one counter file. The base unit is tokens, not bytes. |
| `cubit_context_counter_limit_tokens` | gauge | `context` | observed context counters with a limit | Token limit of one counter: `context.counters[].limit_tokens` when set, else the file's `limit_tokens`. Omitted when both are zero. |
| `cubit_context_counter_active_sessions` | gauge | `context` | observed context counters | Active sessions according to one counter file. |
| `cubit_workspaces` | gauge | `root` | `workspace-root`, `target-dir` | Workspaces found, labelled or not. |
| `cubit_workspaces_unlabeled` | gauge | `root` | `workspace-root`, `target-dir` | Workspaces beyond `max_workspaces` that got no label. |
| `cubit_workspaces_unlabeled_bytes` | gauge | `root` | `workspace-root`, `target-dir` | Their bytes together. There is no `other` workspace. |
| `cubit_skipped_entries` | gauge | `root`, `reason` | every mode | Entries or subtrees skipped in the last scan. It is a gauge, not a `_total` counter, because it resets every scan. |
| `cubit_scan_duration_seconds` | gauge | `root` | every mode | Wall time of the last scan of this root, including a failed one: a slow failing root shows here while its sizes are stale. |
| `cubit_scan_success` | gauge | `root` | every mode | 1 when the last scan gave a usable result, complete or partial. 0 when it failed and the size series hold the last good values. |
| `cubit_scan_partial` | gauge | `root` | every mode | 1 when some bytes were not measured (a cap cut the scan short, or a subtree was unreadable). Read every size as a lower bound. Never 1 when `cubit_scan_success` is 0. |
| `cubit_scan_last_success_timestamp_seconds` | gauge | `root` | every mode | Unix time of the last scan with `cubit_scan_success` = 1. A stale value with `cubit_scan_success` = 0 is a root that has stopped measuring. |
| `cubit_scan_errors_total` | counter | `root`, `reason` | every mode | Scans of this root that failed or were partial, by cause. A scan increments every reason that applied. Accumulates for the life of the process. |
| `cubit_scans_total` | counter | `result` | process | Scan rounds finished, by result. |
| `cubit_build_info` | gauge | `version`, `revision`, `go_version` | process | Always 1. |

## Label values

These are closed enums, and the schemas use the same values. A new value is a contract change.

- `profile`: `debug`, `release`, `doc`, `incremental`, `other`
- `mode`: `workspace-root`, `target-dir`, `cargo-home`, `sccache`, `go-mod-cache`, `bun-cache`, `npm-cache`
- `kind`: `registry-cache`, `registry-src`, `registry-index`, `git-db`, `git-checkouts`, `cargo-bin`, `sccache`, `go-mod-cache`, `bun-cache`, `npm-cache`
- `skip_reason`: `refused`, `symlink_escape`, `symlink_loop`, `permission_denied`, `foreign_device`, `duplicate_target`, `vanished`, `depth_exceeded`, `dedupe_overflow`, `io_error`
- `error_reason`: `root_missing`, `root_unreadable`, `deadline_exceeded`, `max_files_exceeded`, `subtree_unreadable`
- `warning_reason`: `no_workspaces`, `unmatched_name`
- `pressure`: `normal`, `warn`, `critical`, `unknown`
- `result`: `ok`, `partial`, `failed`

`cubit_skipped_entries` takes a `skip_reason`. `cubit_scan_errors_total` takes an `error_reason`. `warning_reason` appears only in the scan document.

Only `root`, `workspace`, `volume`, `owner` and `context` carry text from the operator. `root`, `volume` and `context` are config aliases; `context` is a slug declared in `context.dirs[]` or `context.counters[]`. `workspace` is a declared name or the sanitized relative path under the root, at most 64 bytes, capped at `max_workspaces` per root; `owner` is a slug from `memory.owner_map` or `other`. None is an absolute path. There is no `host` label (Prometheus already sets `instance`), and no label ever holds an absolute filesystem path.

`cubit plan` emits no metric: a plan is read-only advice from one scan document,
and its total and items live in `cubit.plan/v0` only.

## What each value means

- **Allocated, not apparent.** Sizes are `st_blocks * 512`, the figure `du` reports. APFS clones make it approximate. `cubit_root_bytes` is not comparable to `du -s <root>`: it counts only the measured parts (targets and caches), not source trees and not skipped subtrees.
- **Profiles.** A path component equal to `incremental` puts the bytes under `incremental`. The first component after `target/` otherwise names the profile if it is `debug`, `release` or `doc`. Cross-compile `<triple>/` directories, `tmp` and `package` land in `other`.
- **Duplicate targets.** If two workspaces, or two roots, reach one target dir, the first root in alias order owns it. Later ones skip it as `duplicate_target`. This is settled before the largest-first `max_workspaces` selection, so a duplicate never takes a label slot.
- **Skipped.** Skips never add to any byte total.
  - `refused`: a path on the [refuse list](refuse-list.md).
  - `symlink_escape`, `symlink_loop`: Cubit resolves a symlink only for a configured root or a discovered `target/`. One that escapes the root, or loops, is skipped. Symlinks inside a tree are measured as link bytes and never classified.
  - `permission_denied`, `io_error`: the process could not read it. A directory that was swapped for another between the lstat and the open also counts as `io_error`: its bytes were not measured and the tree may be hostile, so the root is partial and logs a warning.
  - `foreign_device`: a directory on another device.
  - `duplicate_target`: see above.
  - `vanished`: removed while the walk ran, which is normal in a live build tree.
  - `depth_exceeded`: below the fixed depth guard of 64.
  - `dedupe_overflow`: the hardlink set filled, so later hardlinks may be counted twice.
- **Partial.** `permission_denied`, `io_error` and `depth_exceeded` skips leave bytes unmeasured, so they make the root partial, as does a cap hit (`deadline_exceeded`, `max_files_exceeded`). Other skips do not.
- **First success.** A root's size series (`cubit_workspace_*`, `cubit_root_bytes`, `cubit_cache_bytes`, the workspace counts) appear only after its first successful scan. Before that only the health series exist, so a never-measured root cannot read as zero bytes. A series disappears afterwards only when its workspace does.
- **Failed and partial.** A *failed* root keeps its last good values, with `cubit_scan_success` 0. A *partial* root publishes what it measured, with `cubit_scan_partial` 1. A partial scan never falls back to last-good, because a stale number is worse than a lower bound.
- **Exit codes.** `cubit scan` exits 0 when every root is ok and complete, 2 when no root produced a usable result, and 1 in between (some root partial or failed). Codes 0 to 2 print the document on stdout; codes 3 to 6 print nothing there.
- **`result`.** `ok` is every root complete, `partial` is the in-between, `failed` is nothing usable.
- **Hardlinks** are deduplicated within one workspace or cache area, not across them, so a root can total more than `du -s` of the same directories. See [config.md](config.md#measuring-notes).
- **Context.** Context rows are not roots and never colour `overall` or any verdict. A context directory is measured stat-only: directories are opened through `os.Root`, entries are lstat'd, symlinks are never followed and regular files are never opened. A refused subtree or the depth guard makes the row `partial` (`cubit_context_dir_used_bytes` is then a lower bound); a cap or scan cancellation makes it `truncated`; a directory that cannot be listed is `observed: false` with `unobservable` and emits no series. A counter row reads a closed harness-written JSON file once with `O_RDONLY|O_NOFOLLOW|O_NONBLOCK` (unix), a regular-file descriptor check, a 64 KiB cap and the embedded `cubit.context-counters/v0` schema; refused, symlinked, malformed or stale files are `observed: false` with `unobservable` and emit no series. Its `limit_tokens` uses `context.counters[].limit_tokens` when set, else the file's `limit_tokens`.
- **`last_success_at`** is absent from the scan document, not zero, before a root's first successful scan. `unmatched_name` and `no_workspaces` are config-quality warnings in the scan document only; there is no metric for them.
- **Before the first scan finishes**, `/metrics` is not empty: it serves `cubit_build_info` and the counters at 0, and nothing else. No size series exist yet, so a rule must key on `up` or `cubit_scan_success`, never on `absent(cubit_root_bytes)`, which stays silent during exactly the window a fresh install is being watched.
- **Counters and the textfile.** `cubit_scans_total` and `cubit_scan_errors_total` are process-scoped. `serve` writes the same bytes to `cubit.prom` that `/metrics` serves, counters included. `scan --textfile-dir` runs in a fresh process, so its file carries the gauges only: a counter restarting at 0 or 1 on every run would read as a reset on every scrape. In cron mode a failed root also has no last good values, so its size series are absent from the file; `CubitScanFailing` covers that.
- **Never walks on scrape.** `/metrics` serves the last finished scan.

## Alerting

Cubit judges nothing. Thresholds live in Prometheus rules, and anything built on these metrics is YELLOW, never RED. See [`examples/rules/cubit.rules.yml`](../examples/rules/cubit.rules.yml). Growth alerts stay quiet for 24 hours after a root flips between complete and partial, because a lower bound followed by a full scan looks like growth, and after any cap hit, because a cap cuts the scan at a point that moves from scan to scan. A root that stays partial still alerts: its numbers are lower bounds all the way through. `CubitScanPartial` fires only on cap hits (`deadline_exceeded`, `max_files_exceeded`); an unreadable subtree is `CubitSubtreeUnreadable`, which waits 24 hours because on a shared build host one unreadable directory is permanent and harmless.
