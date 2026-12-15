# Reading Cubit from Vigil

Vigil shows a `cubit{}` block: data about disk use on the build hosts, with no status and no severity. Cubit pushes one scan document straight to Vigil, and Vigil projects the block from it. This page says how the push works and which field of the document fills each field of the block, so the producer and the reader stay in step.

The page is the contract. The oracle is [`testdata/vigil/`](../testdata/vigil/): one directory per case, holding the document Cubit sends (`scan.json`, exactly what `cubit scan --json` prints) and the one host entry Vigil shows for it (`block.json`). A test in `internal/collect` projects every `scan.json` with a reference projection and compares the result with its `block.json`, and validates every `scan.json` against [`schemas/cubit.scan.v0.schema.json`](../schemas/cubit.scan.v0.schema.json). Where this page and a pair disagree, the pair wins, and a change to the mapping updates both.

## Transport: push

Cubit POSTs the document to Vigil's testimony route, `POST /v0/testimony/cubit`, with `Authorization: Bearer <token>`:

- `cubit scan --push URL --token-file FILE` pushes once after the scan, after every other output is written (the table, `--json`, and `--textfile-dir`).
- `cubit serve --push URL --token-file FILE` pushes after every scan. A failed push is logged, without the token, and scanning continues: Vigil keeps the last document it accepted, and the next scan pushes again.

The rules are the client's, not the operator's:

- **The body is the document.** It is byte-identical to `cubit scan --json`: `cubit.scan/v0`, two-space indent, trailing newline. There is no second encoding and no field added for the wire.
- **The token comes from a file.** `--token-file` must name one regular file of mode `0600` or tighter; a looser file is refused before anything is sent. Cubit opens it once, checks the opened file and reads from that same descriptor, so a path swapped after the check is not what is read. A symlink is refused where the platform can tell, a FIFO or other non-regular file is refused promptly, and the file may hold at most 4096 bytes. A token with whitespace or a control character is refused with an error that says so. The token is never taken from argv or the environment, never printed, and never part of an error or a log line.
- **The host must be a Vigil push host slug.** With `--push`, the config must set `host:` to `^[a-z][a-z0-9-]{0,25}$` (at most 26 characters): lowercase letters, digits and hyphens, starting with a letter. Vigil's cap is 26 because a drift witness is `cubit-` plus the host, and a summary subject slug is 32 characters. An unset host, or one Vigil cannot spell, is refused at preflight (exit 4 for `scan`, 5 for `serve`) rather than pushed and refused one attempt later.
- **Non-unix platforms.** Where the platform has no `O_NOFOLLOW`, the open can follow a symlink, though the descriptor checks still apply. On Windows the mode check refuses every file, so push is not supported there.
- **The URL is http or https.** It must carry no user information, no query and no fragment. A path prefix is allowed; the route is appended to it. Plain `http` belongs only on an encrypted link: loopback, a private network, or a tunnel that encrypts the whole connection. Cubit does not add TLS.
- **No proxy.** The environment's `HTTP_PROXY`, `HTTPS_PROXY` and `NO_PROXY` are ignored: the client uses its own transport, so a plain-`http` push never hands the bearer token to a proxy the operator did not choose.
- **No redirects.** A 3xx answer is a failure and its target is never contacted. Cubit does not follow a redirect that could carry the token to another host.
- **One attempt, 10 seconds.** There is no retry loop. The deadline covers the call and the answer read.
- **At most 64 KiB of answer.** Anything longer is a failure; the read stops at the cap.

An accepted push is **202** with a `vigil.receipt/v0` (`apiVersion`, `source`, `generated_at`, `received_at`). Cubit reads `apiVersion` and nothing else. The same document pushed twice is idempotent; the same `generated_at` with a different body is **409** `stale_testimony` and changes nothing.

Every other answer is a failure that names the HTTP status and, when Vigil sent one, its `vigil.error/v0` code:

| Answer | Code | Meaning |
|---|---|---|
| 401 | — | the token is missing or wrong; no body detail is distinguishable, by design |
| 403 | `host_mismatch` | the token belongs to another host than the document's `host` |
| 409 | `stale_testimony` | the store already holds a newer document for this host |
| 413 | `body_cap` | the body is over Vigil's 4 MiB testimony cap |
| 400 | `clock_skew`, `schema_major`, `source_unavailable` | refused before the store: a document from the future, an unknown major, or a body the schema refuses |

A failed push from `scan` exits 8, after every other output is written: the scan result is still printed and still valid, and the failure is one line on stderr. A failed push from `serve` is logged and the next scan pushes again. Only the first failure of a streak is logged, then one line when a push succeeds again, so a long outage does not fill the log.

With `--push` absent, Cubit's output is byte-identical to before. `cubit plan` is never pushed: a reclaim plan is local advice, and it changes nothing and reaches no authority.

### Prometheus is an optional sink

The textfile writer is unchanged: `--textfile-dir DIR` still writes `cubit.prom` in node_exporter's textfile format, `/metrics` still serves the last scan, and the example rules in [`examples/rules/`](../examples/rules/) are unchanged. A deployment without a push may keep exporting to Prometheus exactly as before. Vigil no longer asks Prometheus for `cubit_*`; it reads the push instead. One hop replaces the chain from file to collector to scrape to query, and a Prometheus outage no longer blinds Vigil to disk data.

## The block

Vigil's `cubit{}` holds one host entry per configured host, sorted by host slug. Each entry is:

```json
{
  "host": "lab",
  "observed": true,
  "generated_at": "2026-01-15T12:00:00Z",
  "disk": {
    "roots": [
      {
        "alias": "checkout",
        "mode": "workspace-root",
        "bytes": 42000000000,
        "success": true,
        "partial": false,
        "top": [
          {"name": "app-cli", "bytes": 30000000000},
          {"name": "libs/core", "bytes": 11000000000}
        ],
        "caches": []
      }
    ]
  }
}
```

Grouping the collectors under `disk` lets Wave B add `volume`, `cache`, `memory` and `context` beside it, additively.

A host entry takes one of three shapes:

- **Observed.** `observed: true` with `generated_at` and `disk.roots`: the document had at least one usable root. The roots are sorted by `alias`.
- **Unobserved document.** A document that was accepted with `observed: false` gives `{host, observed: false, generated_at}`: Cubit spoke, and said it could not measure. There is no `disk`, because there is nothing to show; it is not zero bytes.
- **No testimony.** A configured host that has never pushed gives `{host, observed: false}`: Vigil has nothing to carry, and no time is invented.

Within a root:

- **`bytes`** is the document's byte count for the root, unchanged. When `success` is false the value is the last good one, or zero when the root has never succeeded; `success` is what tells a reader which.
- **`partial`** is the document's flag: true when some bytes were not measured and every size is a lower bound. It is never true when `success` is false.
- **`top`** is at most five workspaces: the biggest by bytes, ties by name, cut here rather than in the producer so a tie at the cut is deterministic. It is empty for cache modes.
- **`caches`** is every cache area of the root, sorted by `kind`. It is empty for workspace modes.

Both arrays are always present, empty when they do not apply.

## What is never exported

The block is data, and small on purpose. It carries:

- **No status and no severity.** Whether the data is stale or how bad it is belongs to Vigil's own sources row and to nobody's verdict; Cubit's warning rules stay in Prometheus, where they were.
- **No paths.** The scan document has no absolute path in it: `alias` is a config slug and a workspace name is a relative label. The projection still re-checks every name against Cubit's pattern (`^[a-z0-9._-]+(/[a-z0-9._-]+)*$`, at most 64 bytes, no `.` or `..` segment) and drops any name that fails it. A slash inside a name is legal, so a validator uses the pattern, not a ban on `/`.
- **No addresses, and no tailnet names.** A workspace label is split at `/`, and it is dropped when any segment is shaped like an IPv4 address (`^([0-9]{1,3}\.){3}[0-9]{1,3}$`) or ends in the tailnet suffix (`.ts.net`). The first rule is a shape, not an address parser: a segment with a leading zero or a number over 255 is dropped too. The whole label goes, never only the segment. Such labels are legal to Cubit and none may leave it. The `workspace-dropped` pair shows a label that is one such segment and the `workspace-segment` pair shows one in the first, a middle and the last segment, with the near misses that stay: the root's `bytes` still counts what is dropped, and `top` does not name it.
- **No caps, no `valid_for`, no `declaration`.** They are freshness and budget inputs for Vigil's sources row, not block fields. `generated_at` is the only time carried.
- **No profile split, skip counts, durations, error reasons or `resources[]`.** They are in the metrics and the document for whoever needs them; the block stays small. Volumes, host memory and context rows never enlarge `disk` or change `overall`.

## Oracle cases

`testdata/vigil/<case>/{scan.json,block.json}`; `block.json` is one host entry, not a `hosts` array. Regenerate with `UPDATE_VIGIL_ORACLES=1 go test ./internal/collect -run TestVigilOracles` and read the diff.

| Case | What the pair pins |
|---|---|
| `full` | two roots on one host: a workspace root with its largest workspaces and a cargo home with every cache area |
| `partial` | a partial root: `success: true` with `partial: true` and its error reason, sizes as lower bounds |
| `failed-root` | a root that failed and was never measured: `bytes: 0`, `success: false`, no members, beside a healthy root |
| `unobserved` | `observed: false`: the entry carries the flag and `generated_at` and no `disk` |
| `top-cut` | seven workspaces in a root: `top` holds five, biggest first, with a tie cut by name |
| `workspace-dropped` | a workspace label shaped like an IPv4 address and one ending in the tailnet suffix: both in the document, neither in the block |
| `workspace-segment` | an address-shaped or tailnet segment in the first, a middle and the last place of a label, and a quad shape that is no address: all dropped. Kept: the numeric near misses `192.0.2.1000/build` (a run of four digits), `build/192.0.2.5.6` (five runs) and `1.2.3/build` (three runs), and `v1.2.3/build` and `libs/ts.net` |
| `caches` | two cache roots: `caches` sorted by kind and `top` empty |
| `b1-caches` | the B1 cache modes: `go-mod-cache`, `bun-cache` and `npm-cache` roots, each with its one cache kind and `top` empty |
| `b1-resources` | B1 `resources[]` (a volume and host memory) beside a cache root: the document carries them, `disk` is unchanged |
| `b2-context` | B2 `resources[]` rows with `resource_kind: "context"` (a counter, a directory and an unobservable row) beside a cache root: the document carries them, `disk` is unchanged |
