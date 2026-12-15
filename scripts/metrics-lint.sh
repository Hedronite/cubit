#!/usr/bin/env bash
# Run `cubit serve` against a synthetic tree and lint what /metrics serves with
# promtool. Usage: scripts/metrics-lint.sh PROMTOOL_PATH
set -euo pipefail

promtool=${1:?usage: metrics-lint.sh PROMTOOL_PATH}
root=$(git rev-parse --show-toplevel)
work=$(mktemp -d)
pid=""
cleanup() {
  [ -z "$pid" ] || kill "$pid" 2>/dev/null || true
  rm -rf "$work"
}
trap cleanup EXIT

(cd "$root" && go build -o "$work/cubit" ./cmd/cubit)

mkdir -p "$work/ws/app/target/debug" "$work/ws/lib/target/release" "$work/cargohome/bin" "$work/volume" "$work/context-dir"
: > "$work/ws/app/Cargo.toml"
: > "$work/ws/lib/Cargo.toml"
head -c 50000 /dev/zero > "$work/ws/app/target/debug/blob"
head -c 30000 /dev/zero > "$work/ws/lib/target/release/blob"
head -c 10000 /dev/zero > "$work/cargohome/bin/tool"
head -c 4096 /dev/zero > "$work/context-dir/state"
cat > "$work/context-counter.json" <<'JSON'
{"apiVersion":"cubit.context-counters/v0","used_tokens":12000,"limit_tokens":50000,"active_sessions":2}
JSON

cat > "$work/cubit.yaml" <<EOF
apiVersion: cubit.config/v0
host: build-example
scan: {interval: 60s}
roots:
  - {alias: example-projects, path: $work/ws, mode: workspace-root}
  - {alias: example-cargo-home, path: $work/cargohome, mode: cargo-home}
  - {alias: example-missing, path: $work/missing, mode: sccache}
volumes:
  - {alias: example-volume, path: $work/volume}
memory: {enabled: true, top_owners: 2, owner_map: {}}
context:
  dirs:
    - {alias: example-context-dir, path: $work/context-dir, limit_bytes: 5000000}
  counters:
    - {alias: example-context-counter, path: $work/context-counter.json, limit_tokens: 100000}
EOF

addr=127.0.0.1:19101
mkdir "$work/textfile" "$work/cron"
"$work/cubit" serve --config "$work/cubit.yaml" --listen "$addr" --textfile-dir "$work/textfile" 2> "$work/log" &
pid=$!

# Wait for the first scan: the size series appear only after it.
for _ in $(seq 1 50); do
  if curl -fsS "http://$addr/metrics" 2> /dev/null | grep -q '^cubit_root_bytes'; then
    break
  fi
  sleep 0.2
done

curl -fsS "http://$addr/metrics" > "$work/metrics.txt"
grep -q '^cubit_root_bytes{root="example-projects"}' "$work/metrics.txt" || { cat "$work/log" >&2; echo "metrics-lint: no size series after the first scan" >&2; exit 1; }
grep -q '^cubit_scan_success{root="example-missing"} 0' "$work/metrics.txt" || { echo "metrics-lint: the missing root should read success 0" >&2; exit 1; }
grep -q '^cubit_root_info{root="example-missing",mode="sccache"} 1$' "$work/metrics.txt" || { echo "metrics-lint: a failed root should still carry its mode in cubit_root_info" >&2; exit 1; }
grep -q '^cubit_volume_used_bytes{volume="example-volume"}' "$work/metrics.txt" || { echo "metrics-lint: no volume series" >&2; exit 1; }
grep -q '^cubit_memory_total_bytes ' "$work/metrics.txt" || { echo "metrics-lint: no memory series" >&2; exit 1; }
grep -q '^cubit_context_dir_used_bytes{context="example-context-dir"}' "$work/metrics.txt" || { echo "metrics-lint: no context directory series" >&2; exit 1; }
grep -q '^cubit_context_dir_limit_bytes{context="example-context-dir"} 5000000$' "$work/metrics.txt" || { echo "metrics-lint: no context directory limit series" >&2; exit 1; }
grep -q '^cubit_context_counter_used_tokens{context="example-context-counter"} 12000$' "$work/metrics.txt" || { echo "metrics-lint: no context counter used series" >&2; exit 1; }
grep -q '^cubit_context_counter_limit_tokens{context="example-context-counter"} 100000$' "$work/metrics.txt" || { echo "metrics-lint: the configured context token limit should override the file" >&2; exit 1; }
grep -q '^cubit_context_counter_active_sessions{context="example-context-counter"} 2$' "$work/metrics.txt" || { echo "metrics-lint: no context counter sessions series" >&2; exit 1; }
"$promtool" check metrics < "$work/metrics.txt"

# The textfile serve writes is the same bytes /metrics serves.
cmp "$work/metrics.txt" "$work/textfile/cubit.prom" || { echo "metrics-lint: cubit.prom differs from /metrics" >&2; exit 1; }
[ "$(stat -c %a "$work/textfile/cubit.prom" 2> /dev/null || stat -f %Lp "$work/textfile/cubit.prom")" = 644 ] || { echo "metrics-lint: cubit.prom is not mode 0644" >&2; exit 1; }

# Cron mode: a one-shot scan writes gauges only, and promtool accepts them.
status=0
"$work/cubit" scan --config "$work/cubit.yaml" --textfile-dir "$work/cron" > /dev/null 2>&1 || status=$?
[ "$status" -eq 1 ] || { echo "metrics-lint: the one-shot scan exited $status, want 1 (one root is missing)" >&2; exit 1; }
if grep -qE '^cubit_[a-z0-9_]+_total(\{| )' "$work/cron/cubit.prom"; then echo "metrics-lint: counters in a cron-mode file" >&2; exit 1; fi
"$promtool" check metrics < "$work/cron/cubit.prom"
echo "metrics-lint: ok ($(grep -c '^cubit_' "$work/metrics.txt") samples)"
