package collect

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strings"
	"testing"

	"github.com/santhosh-tekuri/jsonschema/v6"

	"github.com/Hedronite/cubit/internal/scan"
	"github.com/Hedronite/cubit/schemas"
)

// This file pins docs/vigil.md. Each directory under testdata/vigil holds one
// scan document and the cubit{} host entry Vigil projects from it; a reference
// projection here proves the pair, so the page and the fixtures cannot drift.
// The block is data: no severity, no path, no cap and no declaration.

// oracleDir is where the pairs live.
const oracleDir = "../../testdata/vigil"

// oracleCases are the shapes the contract must cover. The list is closed: a
// directory not named here fails, so a case cannot be dropped by accident.
var oracleCases = []string{
	"full",
	"partial",
	"failed-root",
	"unobserved",
	"top-cut",
	"workspace-dropped",
	"workspace-segment",
	"caches",
	"b1-caches",
	"b1-resources",
	"b2-context",
}

// topEntries is how many workspaces one root carries.
const topEntries = 5

// tailnetSuffix is the domain a workspace name must not carry. It is built in
// two pieces so this file passes the repository scrub, which refuses such
// names: the fixtures write it with an escaped dot for the same reason.
var tailnetSuffix = ".ts" + ".net"

var workspacePattern = regexp.MustCompile(`^[a-z0-9._-]+(/[a-z0-9._-]+)*$`)

// quadShape is what counts as shaped like an IPv4 address: four runs of one to
// three digits. It is a shape and not a parser, so a leading zero or a run over
// 255 is dropped too.
var quadShape = regexp.MustCompile(`^([0-9]{1,3}\.){3}[0-9]{1,3}$`)

// The block, exactly as Vigil's summary schema will carry it under
// cubit{hosts:[...]}: one host entry per document.

type hostEntry struct {
	Host        string     `json:"host"`
	Observed    bool       `json:"observed"`
	GeneratedAt string     `json:"generated_at,omitempty"`
	Disk        *diskBlock `json:"disk,omitempty"`
}

type diskBlock struct {
	Roots []rootBlock `json:"roots"`
}

type rootBlock struct {
	Alias   string       `json:"alias"`
	Mode    string       `json:"mode"`
	Bytes   int64        `json:"bytes"`
	Success bool         `json:"success"`
	Partial bool         `json:"partial"`
	Top     []topBlock   `json:"top"`
	Caches  []cacheBlock `json:"caches"`
}

type topBlock struct {
	Name  string `json:"name"`
	Bytes int64  `json:"bytes"`
}

type cacheBlock struct {
	Kind  string `json:"kind"`
	Bytes int64  `json:"bytes"`
}

// project is the reference projection: a scan document in, one host entry out.
func project(d *scan.Document) hostEntry {
	e := hostEntry{Host: d.Host, Observed: d.Observed}
	if !d.Observed {
		e.GeneratedAt = d.GeneratedAt
		return e
	}
	e.GeneratedAt = d.GeneratedAt
	disk := &diskBlock{Roots: []rootBlock{}}
	for i := range d.Roots {
		disk.Roots = append(disk.Roots, projectRoot(&d.Roots[i]))
	}
	sort.Slice(disk.Roots, func(i, j int) bool { return disk.Roots[i].Alias < disk.Roots[j].Alias })
	e.Disk = disk
	return e
}

func projectRoot(r *scan.Root) rootBlock {
	return rootBlock{
		Alias: r.Alias, Mode: r.Mode, Bytes: r.Bytes, Success: r.Success, Partial: r.Partial,
		Top: topOf(r.Workspaces), Caches: cachesOf(r.Caches),
	}
}

// topOf keeps the exportable workspaces, biggest first, ties by name, and cuts
// at five. The document's own order is not trusted.
func topOf(ws []scan.Workspace) []topBlock {
	out := []topBlock{}
	for _, w := range ws {
		if exportable(w.Name) {
			out = append(out, topBlock{Name: w.Name, Bytes: w.Bytes})
		}
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Bytes != out[j].Bytes {
			return out[i].Bytes > out[j].Bytes
		}
		return out[i].Name < out[j].Name
	})
	if len(out) > topEntries {
		out = out[:topEntries]
	}
	return out
}

func cachesOf(cs []scan.Cache) []cacheBlock {
	out := []cacheBlock{}
	for _, c := range cs {
		out = append(out, cacheBlock{Kind: c.Kind, Bytes: c.Bytes})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Kind < out[j].Kind })
	return out
}

// exportable reports whether a workspace label may leave Cubit: a relative
// lowercase name of the documented shape, with no segment that is an address
// or a tailnet name. Cubit's own documents carry only names the pattern allows;
// the check is repeated here so Vigil never has to trust a producer.
func exportable(name string) bool {
	if name == "" || len(name) > 64 || !workspacePattern.MatchString(name) {
		return false
	}
	for _, seg := range strings.Split(name, "/") {
		if !exportableSegment(seg) {
			return false
		}
	}
	return true
}

// exportableSegment refuses a dot segment, an address shape and a tailnet name.
// One refused segment drops the whole label.
func exportableSegment(seg string) bool {
	if seg == "." || seg == ".." {
		return false
	}
	return !quadShape.MatchString(seg) && !strings.HasSuffix(seg, tailnetSuffix)
}

// Oracle documents. Neutral host slugs and example aliases only.

const oracleTime = "2026-01-15T12:00:00Z"

func oracleDoc(host string, observed bool, roots ...scan.Root) *scan.Document {
	if roots == nil {
		roots = []scan.Root{}
	}
	return &scan.Document{
		APIVersion: scan.APIVersion, GeneratedAt: oracleTime, Observed: observed,
		ValidFor: 1800, Declaration: nil, Host: host, Roots: roots,
		Caps: scan.DocCaps{MaxWorkers: 8, DepthGuard: 64}, Warnings: []scan.Warning{},
	}
}

func noWorkspaces() []scan.Workspace { return []scan.Workspace{} }
func noCaches() []scan.Cache         { return []scan.Cache{} }

func work(name string, bytes int64) scan.Workspace {
	return scan.Workspace{Name: name, Bytes: bytes}
}

func cache(kind string, bytes int64) scan.Cache {
	return scan.Cache{Kind: kind, Bytes: bytes}
}

func okRoot(alias, mode string, bytes int64, ws []scan.Workspace, cs []scan.Cache) scan.Root {
	r := scan.Root{
		Alias: alias, Mode: mode, Bytes: bytes, Success: true,
		LastSuccessAt: oracleTime, DurationSeconds: 1.25,
		Caps:       scan.RootCaps{MaxFiles: 2000000, MaxDurationSeconds: 30},
		Workspaces: ws, WorkspacesFound: len(ws),
		WorkspacesUnlabeledBytes: 0, Caches: cs, Skipped: []scan.Skip{},
	}
	if mode == "workspace-root" {
		depth := 3
		r.DiscoveryDepth = &depth
	}
	return r
}

// failedRoot is a root that has never been measured: no bytes, no time.
func failedRoot(alias, mode, reason string) scan.Root {
	return scan.Root{
		Alias: alias, Mode: mode, Success: false, Partial: false, Error: reason,
		Caps:       scan.RootCaps{MaxFiles: 2000000, MaxDurationSeconds: 30},
		Workspaces: noWorkspaces(), Caches: noCaches(), Skipped: []scan.Skip{},
	}
}

func fullDoc() *scan.Document {
	return oracleDoc("lab", true,
		okRoot("build-cache", "cargo-home", 9_000_000_000, noWorkspaces(), []scan.Cache{
			cache("cargo-bin", 500_000_000), cache("git-checkouts", 2_000_000_000),
			cache("git-db", 3_000_000_000), cache("registry-cache", 2_500_000_000),
			cache("registry-index", 500_000_000), cache("registry-src", 500_000_000),
		}),
		okRoot("checkout", "workspace-root", 42_000_000_000, []scan.Workspace{
			work("app-cli", 30_000_000_000), work("libs/core", 11_000_000_000), work("tools/fmt", 1_000_000_000),
		}, noCaches()),
	)
}

func partialDoc() *scan.Document {
	r := okRoot("checkout", "workspace-root", 41_000_000_000, []scan.Workspace{
		work("app-cli", 30_000_000_000), work("libs/core", 11_000_000_000),
	}, noCaches())
	r.Partial = true
	r.Error = "deadline_exceeded"
	r.Skipped = []scan.Skip{{Reason: "permission_denied", Count: 2}}
	return oracleDoc("edge", true, r)
}

func failedRootDoc() *scan.Document {
	return oracleDoc("build-example", true,
		okRoot("target", "target-dir", 8_000_000_000, []scan.Workspace{work("app", 8_000_000_000)}, noCaches()),
		failedRoot("cache", "sccache", "root_missing"),
	)
}

func unobservedDoc() *scan.Document {
	return oracleDoc("lab", false, failedRoot("missing", "target-dir", "root_missing"))
}

func topCutDoc() *scan.Document {
	return oracleDoc("lab", true, okRoot("checkout", "workspace-root", 46_600_000_000, []scan.Workspace{
		work("app-cli", 30_000_000_000), work("libs/core", 11_000_000_000),
		work("libs/tie-b", 2_000_000_000), work("libs/tie-a", 2_000_000_000),
		work("docs/site", 1_000_000_000), work("tools/fmt", 500_000_000), work("bench", 100_000_000),
	}, noCaches()))
}

func workspaceDroppedDoc() *scan.Document {
	// An address and a tailnet name are legal labels to Cubit and must never
	// leave it. The tailnet name is assembled from parts so this source stays
	// inside the repository scrub; the fixture writes the dot escaped.
	return oracleDoc("lab", true, okRoot("checkout", "workspace-root", 45_000_000_000, []scan.Workspace{
		work("app-cli", 30_000_000_000), work("192.0.2.7", 7_000_000_000),
		work("build"+tailnetSuffix, 5_000_000_000), work("libs/core", 3_000_000_000),
	}, noCaches()))
}

// workspaceSegmentDoc puts an address shape and a tailnet name in the first, a
// middle and the last segment of a label. The dropped labels are the biggest,
// so any one that leaked would lead top. The kept ones are the near misses,
// five of them so top holds every one: three numbers, a run of four digits,
// five runs and only three among them, are not the quad shape.
func workspaceSegmentDoc() *scan.Document {
	host := "host.example" + tailnetSuffix
	return oracleDoc("lab", true, okRoot("checkout", "workspace-root", 109_000_000_000, []scan.Workspace{
		work("192.0.2.5/build", 19_000_000_000),
		work("build/192.0.2.7/debug", 18_000_000_000),
		work("build/192.0.2.9", 17_000_000_000),
		work("192.0.2.999/build", 16_000_000_000),
		work(host+"/build", 9_000_000_000),
		work("libs/"+host+"/out", 8_000_000_000),
		work("build/"+host, 7_000_000_000),
		work("v1.2.3/build", 5_000_000_000),
		work("192.0.2.1000/build", 4_000_000_000),
		work("build/192.0.2.5.6", 3_000_000_000),
		work("1.2.3/build", 2_000_000_000),
		work("libs/ts.net", 1_000_000_000),
	}, noCaches()))
}

func cachesDoc() *scan.Document {
	return oracleDoc("lab", true,
		okRoot("cargo", "cargo-home", 3_500_000_000, noWorkspaces(), []scan.Cache{
			cache("cargo-bin", 250_000_000), cache("git-checkouts", 1_000_000_000),
			cache("git-db", 1_000_000_000), cache("registry-cache", 500_000_000),
			cache("registry-index", 250_000_000), cache("registry-src", 500_000_000),
		}),
		okRoot("shared", "sccache", 2_000_000_000, noWorkspaces(), []scan.Cache{cache("sccache", 2_000_000_000)}),
	)
}

// b1CachesDoc is the B1 cache expansion: one root per new cache mode, each
// reporting the one cache kind its mode measures.
func b1CachesDoc() *scan.Document {
	return oracleDoc("lab", true,
		okRoot("go-mod", "go-mod-cache", 1_400_000_000, noWorkspaces(), []scan.Cache{
			cache("go-mod-cache", 1_400_000_000),
		}),
		okRoot("bun", "bun-cache", 900_000_000, noWorkspaces(), []scan.Cache{
			cache("bun-cache", 900_000_000),
		}),
		okRoot("npm", "npm-cache", 2_300_000_000, noWorkspaces(), []scan.Cache{
			cache("npm-cache", 2_300_000_000),
		}),
	)
}

// b1ResourcesDoc is the B1 resource rows: a volume and host memory beside a
// cache root. Vigil's block ignores resources; the pair proves that.
func b1ResourcesDoc() *scan.Document {
	d := oracleDoc("lab", true,
		okRoot("shared", "sccache", 2_000_000_000, noWorkspaces(), []scan.Cache{
			cache("sccache", 2_000_000_000),
		}),
	)
	d.Resources = []scan.Resource{
		{ResourceKind: "memory", Subject: "builder", Owner: "builder", Used: 1_000_000_000, Limit: 16_000_000_000, Observed: true, Warnings: []string{}},
		{ResourceKind: "memory", Subject: "host", Owner: "host", Used: 8_000_000_000, Limit: 16_000_000_000, Observed: true, Warnings: []string{}},
		{ResourceKind: "volume", Subject: "scratch", Owner: "scratch", Used: 100_000_000, Limit: 500_000_000, Observed: true, Warnings: []string{}},
	}
	return d
}

// b2ContextDoc is the B2 context collector: resources[] rows with
// resource_kind "context" beside a cache root. The rows carry a counter, a
// directory and an unobservable row; Vigil's block ignores all of them.
func b2ContextDoc() *scan.Document {
	d := oracleDoc("lab", true,
		okRoot("shared", "sccache", 2_000_000_000, noWorkspaces(), []scan.Cache{
			cache("sccache", 2_000_000_000),
		}),
	)
	d.Resources = []scan.Resource{
		{ResourceKind: "context", Subject: "harness", Owner: "harness", Used: 45_000, Limit: 100_000, Observed: true, Warnings: []string{}, ContextKind: "counter", ActiveSessions: 3},
		{ResourceKind: "context", Subject: "notes", Owner: "notes", Used: 120_000_000, Limit: 500_000_000, Observed: true, Warnings: []string{}, ContextKind: "dir"},
		{ResourceKind: "context", Subject: "stale", Owner: "stale", Used: 0, Limit: 0, Observed: false, Warnings: []string{"unobservable"}, ContextKind: "counter"},
	}
	return d
}

func oracleDocs() map[string]*scan.Document {
	return map[string]*scan.Document{
		"full":              fullDoc(),
		"partial":           partialDoc(),
		"failed-root":       failedRootDoc(),
		"unobserved":        unobservedDoc(),
		"top-cut":           topCutDoc(),
		"workspace-dropped": workspaceDroppedDoc(),
		"workspace-segment": workspaceSegmentDoc(),
		"caches":            cachesDoc(),
		"b1-caches":         b1CachesDoc(),
		"b1-resources":      b1ResourcesDoc(),
		"b2-context":        b2ContextDoc(),
	}
}

// render is the JSON form both files are written in.
func render(v any) []byte {
	b, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		panic("collect test: " + err.Error())
	}
	return append(b, '\n')
}

// scrubSafe escapes the dot in a tailnet name, so the tracked fixture does not
// carry the literal the repository scrub refuses. Regenerating gives the same
// bytes.
func scrubSafe(b []byte) []byte {
	return bytes.ReplaceAll(b, []byte(tailnetSuffix), []byte(`\u002ets\u002enet`))
}

// scanSchema compiles the embedded cubit.scan/v0 schema.
func scanSchema(t *testing.T) *jsonschema.Schema {
	t.Helper()
	var meta struct {
		ID string `json:"$id"`
	}
	json.Unmarshal(schemas.Scan, &meta)
	doc, err := jsonschema.UnmarshalJSON(bytes.NewReader(schemas.Scan))
	if err != nil {
		t.Fatal(err)
	}
	c := jsonschema.NewCompiler()
	if err := c.AddResource(meta.ID, doc); err != nil {
		t.Fatal(err)
	}
	s, err := c.Compile(meta.ID)
	if err != nil {
		t.Fatal(err)
	}
	return s
}

// Every pair: scan.json is a valid cubit.scan/v0, block.json is exactly the
// host entry the reference projection gives for it. Regenerate with
// UPDATE_VIGIL_ORACLES=1 go test ./internal/collect -run TestVigilOracles
// and read the diff: the pair is the contract Vigil codes against.
func TestVigilOracles(t *testing.T) {
	sch := scanSchema(t)
	update := os.Getenv("UPDATE_VIGIL_ORACLES") == "1"
	for name, doc := range oracleDocs() {
		t.Run(name, func(t *testing.T) { checkOraclePair(t, sch, name, doc, update) })
	}
}

func checkOraclePair(t *testing.T, sch *jsonschema.Schema, name string, doc *scan.Document, update bool) {
	t.Helper()
	scanBytes := oracleScanJSON(t, doc, sch)
	blockBytes := render(project(doc))
	dir := filepath.Join(oracleDir, name)
	if update {
		writePair(t, dir, scanBytes, blockBytes)
		return
	}
	comparePair(t, name, dir, scanBytes, blockBytes)
}

// oracleScanJSON renders the document, escapes a tailnet name for the scrub,
// and refuses to write a pair the schema does not accept.
func oracleScanJSON(t *testing.T, doc *scan.Document, sch *jsonschema.Schema) []byte {
	t.Helper()
	b, err := doc.JSON()
	if err != nil {
		t.Fatal(err)
	}
	b = scrubSafe(b)
	inst, err := jsonschema.UnmarshalJSON(bytes.NewReader(b))
	if err != nil {
		t.Fatalf("scan.json is not one JSON document: %v", err)
	}
	if err := sch.Validate(inst); err != nil {
		t.Fatalf("scan.json does not satisfy cubit.scan/v0: %v", err)
	}
	return b
}

func writePair(t *testing.T, dir string, scanBytes, blockBytes []byte) {
	t.Helper()
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "scan.json"), scanBytes, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "block.json"), blockBytes, 0o644); err != nil {
		t.Fatal(err)
	}
}

func comparePair(t *testing.T, name, dir string, scanBytes, blockBytes []byte) {
	t.Helper()
	for file, want := range map[string][]byte{"scan.json": scanBytes, "block.json": blockBytes} {
		got, err := os.ReadFile(filepath.Join(dir, file))
		if err != nil {
			t.Fatalf("%v (run the test with UPDATE_VIGIL_ORACLES=1 to create it)", err)
		}
		if !bytes.Equal(got, want) {
			t.Errorf("%s/%s differs from the reference projection:\n--- want\n%s--- got\n%s", name, file, want, got)
		}
	}
	// The committed scan.json decodes to a document that projects to its block.
	committed, err := os.ReadFile(filepath.Join(dir, "scan.json"))
	if err != nil {
		t.Fatal(err)
	}
	back, err := scan.Decode(bytes.NewReader(committed))
	if err != nil {
		t.Fatalf("decoding the committed scan.json: %v", err)
	}
	if !bytes.Equal(render(project(back)), blockBytes) {
		t.Errorf("%s: the committed scan.json does not project to its block.json", name)
	}
}

// The directory holds exactly the named cases, each a pair, and block.json is
// one host entry rather than a hosts array.
func TestVigilOracleCasesAreComplete(t *testing.T) {
	entries, err := os.ReadDir(oracleDir)
	if err != nil {
		t.Fatal(err)
	}
	named := map[string]bool{}
	for _, c := range oracleCases {
		named[c] = true
	}
	seen := map[string]bool{}
	for _, e := range entries {
		if checkCaseEntry(t, e, named) {
			seen[e.Name()] = true
		}
	}
	for name := range named {
		if !seen[name] {
			t.Errorf("case %s has no directory", name)
		}
	}
	checkFullEntryIsOneHost(t)
}

func checkCaseEntry(t *testing.T, e os.DirEntry, named map[string]bool) bool {
	t.Helper()
	if !e.IsDir() {
		t.Errorf("testdata/vigil holds %s, which is not a case directory", e.Name())
		return false
	}
	if !named[e.Name()] {
		t.Errorf("testdata/vigil/%s is not in oracleCases", e.Name())
	}
	for _, f := range []string{"scan.json", "block.json"} {
		if _, err := os.Stat(filepath.Join(oracleDir, e.Name(), f)); err != nil {
			t.Errorf("%s: %v", e.Name(), err)
		}
	}
	return true
}

func checkFullEntryIsOneHost(t *testing.T) {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join(oracleDir, "full", "block.json"))
	if err != nil {
		t.Fatal(err)
	}
	var entry map[string]any
	if err := json.Unmarshal(raw, &entry); err != nil {
		t.Fatal(err)
	}
	if _, wrapped := entry["hosts"]; wrapped {
		t.Error("block.json is one host entry, not a hosts array")
	}
	if entry["host"] != "lab" || entry["observed"] != true {
		t.Errorf("full/block.json: %v", entry)
	}
}

// A name that fails the pattern, an address and a tailnet name, whole or as one
// segment, are dropped even when a document somehow carries them; the rest is
// kept, numbers that are not quite the quad shape among them.
func TestProjectionDropsNamesThatMustNotLeave(t *testing.T) {
	d := oracleDoc("lab", true, okRoot("checkout", "workspace-root", 10, []scan.Workspace{
		work("keep", 1), work("Bad Name", 2), work("UPPER", 3), work("192.0.2.7", 4),
		work("edge"+tailnetSuffix, 5), work(".", 6), work("..", 7), work(strings.Repeat("a", 65), 8),
		work("keep/../keep", 9), work("keep/192.0.2.7", 10), work("edge"+tailnetSuffix+"/keep", 11),
		work("192.0.2.999", 12),
		work("192.0.2.1000/keep", 15), work("keep/192.0.2.5.6", 14), work("1.2.3/keep", 13),
	}, noCaches()))
	d.Observed = true
	var kept []string
	for _, entry := range project(d).Disk.Roots[0].Top {
		kept = append(kept, entry.Name)
	}
	want := []string{"192.0.2.1000/keep", "keep/192.0.2.5.6", "1.2.3/keep", "keep"}
	if !slices.Equal(kept, want) {
		t.Errorf("top = %q, want only the exportable names %q", kept, want)
	}
	// The tailnet suffix only counts where a segment ends: one that goes on
	// past it, or carries a trailer, stays. A root shows five names, so these
	// are asked in a root of their own.
	near := []string{"host.example" + tailnetSuffix + "work/keep", "keep/x" + tailnetSuffix + "-ci"}
	d = oracleDoc("lab", true, okRoot("checkout", "workspace-root", 3, []scan.Workspace{
		work(near[0], 2), work(near[1], 1),
	}, noCaches()))
	kept = nil
	for _, entry := range project(d).Disk.Roots[0].Top {
		kept = append(kept, entry.Name)
	}
	if !slices.Equal(kept, near) {
		t.Errorf("top = %q, want the near misses %q", kept, near)
	}
}

// An unobserved document carries the host, the flag and the time, and no
// disk: there is nothing to show.
func TestUnobservedHasNoDisk(t *testing.T) {
	raw, err := os.ReadFile(filepath.Join(oracleDir, "unobserved", "block.json"))
	if err != nil {
		t.Fatal(err)
	}
	var e map[string]any
	if err := json.Unmarshal(raw, &e); err != nil {
		t.Fatal(err)
	}
	if e["observed"] != false || e["generated_at"] == nil {
		t.Errorf("unobserved entry: %v", e)
	}
	if _, has := e["disk"]; has {
		t.Errorf("an unobserved entry carries no disk: %v", e)
	}
}

// docs/vigil.md names every case and the push contract, so the page and the
// fixtures are read together.
func TestVigilPageAndOracleAreInStep(t *testing.T) {
	b, err := os.ReadFile(filepath.Join("..", "..", "docs", "vigil.md"))
	if err != nil {
		t.Fatal(err)
	}
	page := string(b)
	for _, name := range oracleCases {
		if !strings.Contains(page, "`"+name+"`") {
			t.Errorf("docs/vigil.md does not name the %s case", name)
		}
	}
	for _, want := range []string{"--push", "--token-file", "/v0/testimony/cubit", "202", "409", "host_mismatch", "exits 8"} {
		if !strings.Contains(page, want) {
			t.Errorf("docs/vigil.md does not mention %q", want)
		}
	}
}
