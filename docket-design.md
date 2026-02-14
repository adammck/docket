# docket: incremental test collection index service

*docket (n.): a register of cases awaiting action in a court. here, a register of test cases awaiting execution. from the legal term for a list of matters to be tried.*

## problem

pytest collection (`--collect-only`) in our monorepo takes ~10 minutes. this is single-process and blocks CI pipelines. the actual test execution is already parallelized and tolerable. we need to eliminate collection from the critical path by maintaining a precomputed index of all test node IDs and their markers, updated incrementally as commits land.

## non-goals

- test selection based on dependency tracing (no coverage tracing, no import graph analysis)
- replacing pytest's execution phase
- perfect accuracy — greedy/conservative is fine
- adopting a build system (bazel is being evaluated separately)

## overview

a long-running go service that maintains a versioned, in-memory index of all test node IDs and their markers across the monorepo. the index is stored as a persistent (copy-on-write) trie, keyed on file path segments, where each commit produces a new version that structurally shares unchanged subtrees with its parent. the service exposes an HTTP API for CI jobs to query "what tests exist in these packages at this ref?" without invoking the test runner.

the core is language-agnostic. test discovery is delegated to a pluggable `Collector` interface. the initial implementation supports pytest; the interface is designed to support go, rust, and other languages in the future.

## data model

### test entry

```
TestEntry {
    NodeID    string   // opaque, collector-specific. e.g. "TestClass::test_method" (pytest),
                       // "TestFuncName" (go), "module::test_name" (rust)
    Markers   uint64   // bitset; bit positions correspond to entries in the marker registry
}
```

`NodeID` is an opaque string produced by the collector. the core never parses, splits, or interprets it. it is stored as-is and returned to callers as-is. the full test identifier for output is `FilePath + separator + NodeID`, where `separator` is collector-specific (see collector interface below).

### trie structure

the trie is keyed on **file path segments only** (split on `/`). leaf nodes are test files, and each leaf holds a flat `[]TestEntry`. the core never decomposes node IDs into sub-segments — class/method hierarchy within a file is opaque to the trie.

```
Root
├── pkg/
│   ├── foo/
│   │   └── tests/
│   │       ├── test_bar.py → [
│   │       │     {NodeID: "TestClass::test_one",  Markers: 0b01},
│   │       │     {NodeID: "TestClass::test_two",  Markers: 0b11},
│   │       │     {NodeID: "test_standalone",       Markers: 0b01},
│   │       │   ]
│   │       └── test_baz.py → [
│   │             {NodeID: "test_three", Markers: 0b01},
│   │           ]
│   └── bar/
│       └── ...
└── lib/
    └── ...
```

this means:

- querying a package (`pkg/foo/`) is a subtree traversal collecting all `[]TestEntry` from file nodes below it
- querying a specific file is a direct node lookup
- the trie has ~thousands of nodes (one per directory/file) rather than ~millions (one per test), reducing memory overhead and simplifying the implementation
- no language-specific separators (`::`, etc.) appear in the trie — they're handled entirely by the collector when constructing full output IDs

### full test ID reconstruction

when returning test IDs to callers, the service reconstructs full identifiers:

```
full_id = file_path + collector.Separator() + entry.NodeID
```

for pytest, `Separator()` returns `"::"`, producing e.g. `pkg/foo/tests/test_bar.py::TestClass::test_one`.

this keeps all language-specific formatting in the collector. the core only knows about file paths and opaque node ID strings.

### dep pragmas

test files may declare explicit dependencies on non-test files via a pragma comment:

```python
# docket(dep): utils.py                  — exact file match
# docket(dep): foo/bar/utils.py           — exact file match
# docket(dep): foo/bar/                   — directory prefix match (trailing slash required)
# docket(dep): ../../lib/schemas/         — directory prefix match (resolved to absolute path)

@pytest.mark.parametrize("model", MODELS)  # docket(dep): models.yaml
def test_model(model): ...
```

the pragma format is: `# docket(dep): <prefix>` anywhere in the file. `<prefix>` is a path (file or directory) relative to the test file's directory. a trailing `/` denotes a directory match; without it, the match is exact. multiple pragmas per file are allowed.

these are parsed by the collection plugin via regex (`#\s*docket\(dep\):\s*(.+)`) and emitted alongside test entries. the service resolves relative paths to absolute repo paths and stores them:

```
DepPrefix {
    TestFilePath  string   // the test file declaring the dependency
    Prefix        string   // resolved absolute repo path (file or dir prefix)
}
```

at diff classification time, the service maintains an inverted index: `prefix → []test_file_path`. when a non-test file appears in the diff, it is checked against this inverted index using the following matching rule:

- if the registered prefix ends with `/`, it's a **directory match**: the changed file matches if its path starts with the prefix. e.g. prefix `foo/bar/` matches `foo/bar/baz.py` and `foo/bar/sub/x.py`.
- otherwise, it's an **exact file match**: the changed file matches only if its path equals the prefix exactly. e.g. prefix `foo/bar/utils.py` matches `foo/bar/utils.py` but NOT `foo/bar/utils.py.bak`.

this follows `.gitignore` conventions and avoids false positives from naive prefix matching on file paths.

the inverted index is small in practice — almost all test files have zero dep pragmas. only the unusual cases (dynamic parametrize, schema-driven test generation) need them.

**consistency:** if a pragma is added, removed, or changed, the test file itself is in the diff, so it gets re-collected and the dep prefix list is updated. no special handling needed.

### marker registry

a global ordered list of marker strings. the index of a marker in this list is its bit position in the `Markers` bitset. e.g. if the registry is `["unit", "integration", "slow"]`, then a test with markers `unit` and `slow` has `Markers = 0b101 = 5`.

uint64 gives us 64 distinct markers. if we ever exceed that, switch to a `[]uint64` or bitset type — but 64 should be sufficient for now.

new markers are appended to the registry. marker IDs are never reused or reordered; this is append-only. the registry is persisted alongside the index.

**concurrency:** the full registry is loaded into memory at startup. a sync.Mutex guards append operations. when a collection worker encounters an unknown marker, it acquires the lock, checks again (double-check pattern), appends to the in-memory list, and persists via `INSERT INTO markers(name) VALUES($1) ON CONFLICT(name) DO NOTHING` followed by `SELECT id FROM markers WHERE name = $1`. new markers are rare (the registry stabilizes quickly after the first full collection), so contention is negligible.

### the trie (persistent data structure)

the trie described above is a persistent (immutable, structurally-shared) data structure. this section describes the sharing and versioning semantics.

**structural sharing:** when a new commit only changes `pkg/foo/`, we create a new root node whose `pkg/foo/` child points to a freshly-built subtree, but whose `pkg/bar/` and `lib/` children point to the same nodes as the previous version. this is the same principle as git tree objects, clojure persistent data structures, and HAMT.

**versioning:** each indexed commit has a pointer to its root trie node. multiple versions coexist in memory simultaneously. unreferenced subtrees are eligible for GC.

**querying a package:** to enumerate all tests in `pkg/foo/`, traverse the trie to the `pkg/foo/` node and collect all leaves in its subtree. this is O(subtree size), not O(total index size).

**applying a delta:** re-collect the changed files (or directories, for conftest/config changes), build new leaf nodes for those files, and create a new root that swaps in the updated subtrees. everything else is shared. this is the fundamental operation.

### versioned refs

```
RefIndex {
    CommitSHA    string
    ParentSHA    string      // the indexed commit this was derived from (empty for full snapshots)
    Root         *TrieNode   // pointer to the root of the trie for this version
    Timestamp    time.Time   // when this ref was indexed
    IsFull       bool        // true if this was built from a full collection, not a delta
    LastQueried  time.Time   // last time this ref was accessed via the query API; used for eviction
}
```

the service maintains a map of `commit_sha → RefIndex`. the in-memory trie nodes are shared across refs.

## indexing

### trigger sources

indexing of a commit is triggered by any of:

1. **git webhook** — POST from the git host on push to any branch. highest priority, lowest latency.
2. **SQS consumer** — consumes from an existing queue that receives push events. alternative to webhooks where infra already exists.
3. **lazy on query** — if a `POST /tests` request is received for an unknown ref, the service indexes it on the fly and blocks the caller until complete. this handles the race where a CI job reacts to a push faster than the webhook/SQS path.

all three paths funnel into the same internal `IndexCommit(sha)` method.

### singleflight

concurrent requests to index the same commit SHA are deduplicated using `golang.org/x/sync/singleflight`. only one goroutine performs the actual collection; all others block on the result. keyed on commit SHA.

### the indexing algorithm

```
IndexCommit(sha):
    1. singleflight gate on sha
    2. if sha already indexed, return
    3. fetch the local bare clone: git fetch origin
    4. find the nearest indexed ancestor:
        walk git parents of sha using first-parent-preferred BFS:
        at each commit, check the first parent before other parents.
        for merge commits, the first parent is the branch being merged into
        (typically main), which is most likely to be indexed and produces the
        most intuitive diff (the feature branch changes). only explore
        non-first parents if the first-parent chain doesn't yield an indexed
        ancestor. stop if we exceed MAX_ANCESTOR_WALK (100).
        if no ancestor found, fall through to full collection.
    5. if ancestor found:
        a. git diff --name-status ancestor..sha → list of (status, file_path)
           where status is A (added), M (modified), D (deleted), R (renamed).
           renamed files are treated as a delete of the old path + add of the
           new path.
        b. classify each changed file via `collector.ClassifyFile(path)`:
            - Conftest: invalidate everything at and below its directory
              (for python: conftest.py; scope follows directory hierarchy,
               not package boundaries).
              **special case:** if the conftest is at the repo root, short-circuit
              the entire delta path and fall through to full collection (step 6).
              the delta path would produce the same result but with O(all packages)
              individual collections instead of one batched run.
            - Config: invalidate the containing package
              (for python: pyproject.toml / pytest.ini / setup.cfg)
            - Test: invalidate only that file
              (for python: test_*.py / *_test.py)
            - Ignore: check against the dep pragma inverted index. if the
              file's path matches any registered prefix, invalidate the
              corresponding test files. otherwise, skip.
              see "dep pragmas" in the data model section and
              "known limitations" below.
        c. deduplicate: if a directory is invalidated, don't also invalidate
           individual files within it
        d. for each invalidation target:
            - if target is a file: collector.Collect(ctx, [file])
            - if target is a directory: collector.Collect(ctx, [dir])
        e. build new trie version:
            - clone ancestor's root (structural sharing)
            - for each re-collected file (status A or M): replace that file's
              subtree in the trie with the freshly collected entries
            - for each deleted file (status D): remove its node from the trie
              and write a tombstone to postgres
        f. persist delta to postgres (only changed files' entries)
        g. register RefIndex for sha
    6. if no ancestor found (or force-full requested):
        a. for each package in the repo:
            collector.Collect(ctx, [package_dir])
        b. build complete trie from scratch
        c. persist as full snapshot to postgres
        d. register RefIndex for sha
```

### package detection

a "package" is a directory containing a `pyproject.toml` or `setup.py` or `setup.cfg` with test configuration. the set of recognized package root markers is collector-specific and configurable.

mapping changed files → packages: walk up from each changed file path until hitting a package root marker. deduplicate.

**edge case — repo root as implicit package:** if the walk reaches the repo root without finding a package marker, the repo root is treated as the package. this handles monorepos with top-level `tests/` directories that aren't inside a declared package.

**edge case — nested packages:** if packages are nested (e.g. `pkg/foo/` contains `pyproject.toml` and so does `pkg/foo/sub/`), the nearest ancestor package wins. a file at `pkg/foo/sub/tests/test_x.py` belongs to `pkg/foo/sub/`, not `pkg/foo/`.

the list of packages can itself be cached and invalidated when package root marker files appear in a diff.

### collector interface

the collector is the only pytest-coupled component. it is defined as a go interface to allow future language support (go, rust, etc.) and to enable testing without a real repo or python installation.

```go
type FileClass int
const (
    FileClassIgnore    FileClass = iota
    FileClassTest                // test file: invalidate this file only
    FileClassConfig              // package config: invalidate the containing package
    FileClassConftest            // scoped config: invalidate this directory and below
)

type CollectedFile struct {
    FilePath   string       // repo-relative path
    Tests      []TestEntry
    DepPragmas []string     // resolved dep prefixes
}

type Collector interface {
    // Collect runs test discovery on the given file or directory targets
    // and returns collected tests grouped by file.
    Collect(ctx context.Context, targets []string) ([]CollectedFile, error)

    // ClassifyFile determines how a changed file affects the index.
    ClassifyFile(path string) FileClass

    // TestFilePattern returns the glob patterns that identify test files
    // (e.g. ["test_*.py", "*_test.py"] for python).
    TestFilePattern() []string

    // Separator returns the string used to join file path and node ID
    // when constructing full test identifiers for output.
    // e.g. "::" for pytest, "/" for go test, "::" for rust.
    Separator() string
}
```

**implementations:**

- `PytestCollector`: the real implementation. invokes `pytest --collect-only` with the docket plugin, parses JSON output, resolves dep pragma paths. file classification: `test_*.py`/`*_test.py` → Test, `conftest.py` → Conftest, `pyproject.toml`/`pytest.ini`/`setup.cfg` → Config, everything else → Ignore.

- `StubCollector`: for integration testing. reads canned `CollectedFile` data from a fixture directory or in-memory map. file classification is configurable. no external dependencies. used to verify that the trie, delta chain, persistence, and API work correctly without pytest or a real git repo.

the core indexing logic (`IndexCommit`) receives a `Collector` via dependency injection and never references pytest directly.

### dep pragma syntax

the dep pragma comment format is collector-specific:

- python: `# docket(dep): <prefix>`
- go (future): `// docket(dep): <prefix>`
- rust (future): `// docket(dep): <prefix>`

the `Collector` implementation is responsible for parsing pragmas from the source files it knows about. the core only sees resolved path prefixes.

### pytest collection

the `PytestCollector` invokes pytest with a custom plugin that outputs structured JSON. this is preferred over parsing `pytest --collect-only -q` output, which is human-readable, fragile across pytest versions, and doesn't include markers.

the plugin is shipped with the service (embedded via `//go:embed`) and injected at runtime via `-p`. output format:

```json
{"file_path": "tests/test_foo.py", "node_id": "TestClass::test_method", "markers": ["unit", "slow"]}
```

the plugin (~30 lines of python):

```python
# docket_collector.py
import json
import re
import sys
import pytest

DEP_RE = re.compile(r"#\s*docket\(dep\):\s*(.+)")

def _scan_dep_pragmas(fspath):
    pragmas = []
    try:
        for line in fspath.read_text().splitlines():
            m = DEP_RE.search(line)
            if m:
                pragmas.append(m.group(1).strip())
    except Exception:
        pass
    return pragmas

def pytest_collection_modifyitems(items, config):
    seen_files = set()
    for item in items:
        markers = [m.name for m in item.iter_markers()]
        fspath = str(item.fspath)
        # item.nodeid is e.g. "tests/test_foo.py::TestClass::test_method"
        # split into file_path and intra-file node_id
        parts = item.nodeid.split("::", 1)
        file_path = parts[0]
        intra_id = parts[1] if len(parts) > 1 else ""
        entry = {"file_path": file_path, "node_id": intra_id, "markers": markers}
        if fspath not in seen_files:
            seen_files.add(fspath)
            deps = _scan_dep_pragmas(item.fspath)
            if deps:
                entry["dep_pragmas"] = deps
        print(json.dumps(entry))
    sys.stdout.flush()
    pytest.exit("collection complete", returncode=0)
```

the service writes this file to a tempdir and injects it via `-p`. this way we don't depend on or modify the repo's conftest files.

### parallelism

collection for multiple targets can run in parallel (bounded concurrency via a configurable worker pool, default: 8). each target's collection is independent. the indexing algorithm dispatches all invalidated targets to the pool and waits for all results before building the new trie version.

## querying

### API

the primary (and initially only) query endpoint:

```
POST /tests
{
    "ref": "<commit_sha>",
    "base_ref": "<commit_sha>",   // optional; typically the merge base with main.
                                   // if omitted, return all tests at ref.
    "markers": ["unit", "slow"]   // optional; OR semantics. omit for all tests.
}

→ 200 OK
{
    "tests": [
        "pkg/foo/tests/test_bar.py::TestClass::test_one",
        "pkg/foo/tests/test_bar.py::TestClass::test_two",
        "pkg/foo/tests/test_baz.py::test_three"
    ],
    "ref_indexed": true,
    "base_ref_indexed": true
}
```

the service computes the diff between `ref` and `base_ref` internally (it has git access) to determine which tests the caller should run. **this is distinct from the index-time diff** (see below). the caller never provides a diff.

if either ref is not yet indexed, the service indexes it on the fly (lazy path) and blocks the caller until complete. the response indicates whether indexing was already done or triggered on demand (for observability, not correctness).

if `base_ref` is omitted, return all tests at `ref` (full-suite mode).

### two kinds of diff

the service performs diffs in two different contexts for two different purposes:

**index-time diff** (`nearest_indexed_ancestor..new_commit`): used by `IndexCommit` to determine which files need re-collection to keep the index accurate. uses `ClassifyFile`, dep pragmas, fine-grained invalidation. this is about **index correctness** — ensuring the trie reflects what the test runner would actually collect.

**query-time diff** (`base_ref..ref`): used by `POST /tests` to determine which tests the caller should run for their changeset. this is about **test selection** — finding the right tests to exercise the code that changed. the logic is simpler and deliberately more conservative than index-time classification:

```
QueryTests(ref, base_ref, markers):
    1. ensure ref is indexed (lazy-index if not)
    2. ensure base_ref is indexed (lazy-index if not)
    3. git diff --name-status base_ref..ref → changed_files (with status)
    4. map changed_files → affected_packages:
        for each changed file, walk up to the nearest package root.
        deduplicate.
        note: ALL changed files contribute here, including non-test source
        files. changing utils.py means "run pkg/foo's tests" even though
        utils.py doesn't affect the index. this is the conservative/correct
        behavior for test selection.
        however: only include a package if it actually has tests in the trie
        at ref. files outside any test-bearing package (e.g. CI config,
        docs, root-level READMEs) are ignored. this prevents a top-level
        file change from triggering a full suite run via the implicit
        repo-root package.
    5. for each affected_package, collect all test node IDs from the
       trie at ref (subtree traversal under that package's node)
    6. if markers specified, filter: test.Markers & requested_mask != 0
    7. return the union of matching test node IDs
```

**key distinction:** `ClassifyFile` and dep pragmas are NOT used at query time. they are index-maintenance concerns. the query-time path treats any file change in a package as "run that package's tests." this is intentionally greedy — we'd rather run a few extra tests than miss coverage.

**trigger-only endpoint** (for webhooks/SQS, fire-and-forget):

```
POST /index
{
    "ref": "<commit_sha>",
    "force_full": false        // if true, skip delta path and do full collection
}

→ 202 Accepted
```

kicks off indexing asynchronously. returns immediately. used by webhooks to warm the index ahead of CI queries.

**admin endpoints:**

```
POST /gc          — trigger compaction + pruning
GET  /status      — indexed ref count, memory usage, marker registry, etc.
```

### marker filtering

convert the requested marker names to a bitmask via the marker registry, then AND against each test's marker bitset during trie traversal:

```
requested_mask = registry.ToBitmask(requested_markers)
for each leaf in subtree:
    if leaf.Markers & requested_mask != 0:
        include(leaf)
```

### response format

the response is a flat list of full test identifiers, constructed as `file_path + collector.Separator() + node_id`. for pytest, this produces IDs suitable for passing directly to pytest:

```
pkg/foo/tests/test_bar.py::TestClass::test_one
pkg/foo/tests/test_bar.py::TestClass::test_two
pkg/foo/tests/test_baz.py::test_three
```

callers can invoke pytest with these directly: `pytest $(curl -s .../tests | jq -r '.tests[]')` or write them to a file and use `pytest @test_list.txt` (with an xdist-compatible plugin).

## git management

the service maintains a local (non-bare) clone of the monorepo. non-bare because the collector needs a working tree to run against (e.g. pytest --collect-only operates on files on disk). this clone is fully encapsulated — no other process reads or writes to it. the service checks out the target commit (detached HEAD) before each collection. fetches and checkouts are serialized via mutex, so concurrent working-tree access isn't an issue.

### fetching

- on startup: `git fetch origin`
- on webhook/SQS event: `git fetch origin` (or `git fetch origin <ref>` if the event includes the ref)
- periodic poll: configurable interval (e.g. 60s) for dev/test environments where webhooks aren't available. disabled by default.
- on lazy index miss: `git fetch origin` before walking ancestry

fetches are serialized (mutex) to avoid concurrent git operations on the same clone.

### initialization

on first run, clone via `git clone <url> <path>`. subsequent runs reuse the existing clone. the clone path is a config option.

## persistence

### design principle

the trie is a runtime-only data structure. it is never serialized as a trie. the persistence layer uses two backends with different access patterns:

- **blob store (S3/GCS):** full snapshots. ~1M entries, written infrequently, read once on startup. immutable once written.
- **postgres:** delta entries and metadata. small writes per commit, queried on startup to replay deltas in order.

this is a WAL + checkpoint architecture. deltas are the WAL (postgres), snapshots are checkpoints (blob store).

both the blob store and the delta store are accessed via go interfaces to enable pluggable backends and simplified testing:

```go
type BlobStore interface {
    Put(ctx context.Context, key string, data io.Reader) error
    Get(ctx context.Context, key string) (io.ReadCloser, error)
    Delete(ctx context.Context, key string) error
}

type DeltaStore interface {
    SaveSnapshot(ctx context.Context, snap Snapshot) error
    SaveDelta(ctx context.Context, commitSHA string, parentSHA string, entries []DeltaEntry, pragmas []DepPragma) error
    LoadLatestSnapshot(ctx context.Context) (*Snapshot, error)
    LoadDeltasAfter(ctx context.Context, after time.Time) ([]Delta, error)
    DeleteBefore(ctx context.Context, before time.Time) error
    SaveMarker(ctx context.Context, name string) (int, error)
    LoadMarkers(ctx context.Context) ([]string, error)
}
```

in-memory implementations of both interfaces are used in tests alongside the `StubCollector`.

### postgres schema

```sql
CREATE TABLE markers (
    id    SERIAL PRIMARY KEY,
    name  TEXT UNIQUE NOT NULL
);

CREATE TABLE snapshots (
    commit_sha  TEXT PRIMARY KEY,
    parent_sha  TEXT,              -- NULL for full snapshots
    is_full     BOOLEAN NOT NULL,
    blob_key    TEXT,              -- S3/GCS key; only set when is_full=true
    created_at  TIMESTAMPTZ NOT NULL DEFAULT now()
);

-- only delta entries (is_full=false commits) are stored here.
-- full snapshot data lives in the blob store.
CREATE TABLE test_entries (
    commit_sha  TEXT NOT NULL REFERENCES snapshots(commit_sha) ON DELETE CASCADE,
    file_path   TEXT NOT NULL,      -- e.g. "pkg/foo/tests/test_bar.py"
    node_id     TEXT NOT NULL,      -- opaque, collector-specific (e.g. "TestClass::test_method")
    markers     BIGINT NOT NULL,    -- bitset
    PRIMARY KEY (commit_sha, file_path, node_id)
);

CREATE INDEX idx_entries_sha ON test_entries(commit_sha);

-- dep pragma tracking: only delta entries.
CREATE TABLE dep_pragmas (
    commit_sha  TEXT NOT NULL REFERENCES snapshots(commit_sha) ON DELETE CASCADE,
    test_file   TEXT NOT NULL,      -- e.g. "pkg/foo/tests/test_bar.py"
    dep_prefix  TEXT NOT NULL,      -- resolved absolute repo path
    PRIMARY KEY (commit_sha, test_file, dep_prefix)
);

-- delta semantics: if a file appears in a delta, its entries (test_entries
-- and dep_pragmas) completely replace the previous version of that file.
-- tombstone: file_path present with node_id = '', markers = 0.
```

### blob format

full snapshots are serialized as gzipped JSON lines. the blob is self-contained — it embeds the marker registry so it can be interpreted independently of the database (important for disaster recovery and out-of-band debugging).

the first line is a header containing the marker registry:

```jsonl
{"type":"header","markers":["unit","integration","slow"],"commit_sha":"abc123","created_at":"2025-01-15T03:00:00Z"}
```

followed by test entries:

```jsonl
{"file_path":"pkg/foo/tests/test_bar.py","node_id":"TestClass::test_one","markers":5}
{"file_path":"pkg/foo/tests/test_bar.py","node_id":"TestClass::test_two","markers":3}
...
```

followed by a dep pragmas section (delimiter line + entries):

```jsonl
{"type":"dep_pragmas"}
{"test_file":"pkg/foo/tests/test_bar.py","dep_prefix":"pkg/foo/utils.py"}
...
```

~1M entries at ~200 bytes each compresses to roughly 20-30MB gzipped. fast to upload/download, fast to deserialize line-by-line without buffering the whole thing.

blob key convention: `docket/snapshots/<commit_sha>.jsonl.gz`

### write path

- **delta (common case):** insert rows into `test_entries` and `dep_pragmas` in a single postgres transaction. insert a `snapshots` row with `is_full=false, parent_sha=<ancestor>, blob_key=NULL`.
- **full snapshot (periodic):** serialize the current in-memory trie to a gzipped blob, upload to blob store, insert a `snapshots` row with `is_full=true, blob_key=<key>`. no rows in `test_entries` for this commit.

### read path (startup reconstruction)

1. query postgres for the most recent `snapshots` row where `is_full=true` → get `blob_key`.
2. fetch the blob from the store → stream-deserialize into a fresh trie.
3. query postgres for all delta `snapshots` rows with `created_at` after the full snapshot, ordered by `created_at`.
4. for each delta, load its `test_entries` and `dep_pragmas` from postgres, apply to the trie (replace file subtrees, update dep prefix index).
5. register a trie version for each commit along the way.

### compaction

compaction creates a new full snapshot and prunes old deltas. can run in a background goroutine or a separate process.

1. serialize the current in-memory trie at HEAD to a gzipped blob.
2. upload to blob store.
3. insert a new full snapshot row in postgres.
4. delete all `snapshots` rows (and cascading `test_entries`/`dep_pragmas`) older than the retention window (default 2 weeks) that are ancestors of the new snapshot.
5. optionally delete old blobs from the store.

### external dependencies

- **postgres:** connection via standard DSN. assume HA. the service handles transient failures with retry/backoff but is not responsible for postgres lifecycle.
- **blob store:** S3-compatible or GCS. configured via bucket + credentials. the service handles transient failures with retry/backoff.

## garbage collection

### in-memory ref eviction

without eviction, indexing every push to every branch grows the in-memory ref set unboundedly. the eviction policy:

- **main refs:** retained indefinitely (cheap — structurally shared with neighbors via the persistent trie). pruned only during compaction when older than the retention window.
- **non-main refs:** evicted after a configurable TTL since last query (default: 48h). a background goroutine sweeps periodically (e.g. every 10 minutes). eviction removes the ref entry; the trie subtrees become eligible for go GC if no other ref shares them.
- **actively-queried refs:** any query against a ref resets its TTL. this keeps refs alive during active CI pipelines.
- **max refs cap:** as a safety bound, if total in-memory refs exceed a configurable limit (e.g. 10,000), evict least-recently-queried non-main refs until under the cap.

### compaction

compaction is described in the persistence section above. the `POST /gc` admin endpoint triggers compaction on demand. scheduled compaction runs via a cron-like internal scheduler (configurable).

### trie node GC

once a ref is evicted or pruned, its trie root becomes unreachable. go's garbage collector reclaims unreferenced subtrees. structural sharing means only subtrees unique to the removed ref are freed — no manual memory management needed.

## configuration

```yaml
# docket.yaml
git:
  clone_url: "git@github.com:org/monorepo.git"
  clone_path: "/var/lib/docket/repo.git"
  poll_interval: 60s  # 0 to disable polling
  fetch_timeout: 300s

indexing:
  max_ancestor_walk: 100
  collection_workers: 8       # parallel collection invocations
  collection_timeout: 120s    # per-target timeout
  collector: "pytest"         # "pytest" or "stub" (for testing)

collector_pytest:
  python_path: "/usr/bin/python3"
  pytest_args: []             # additional args passed to pytest

server:
  listen: ":8080"

postgres:
  dsn: "postgres://user:pass@host:5432/docket?sslmode=require"
  max_conns: 10

blobstore:
  backend: "s3"               # "s3" or "gcs"
  bucket: "my-bucket"
  prefix: "docket/snapshots/"
  # credentials via standard env vars (AWS_*, GOOGLE_APPLICATION_CREDENTIALS)

gc:
  retention: 336h             # 2 weeks; for compaction/pruning of old snapshots+deltas
  schedule: "0 3 * * *"      # compaction schedule, daily at 3am, cron syntax
  ref_ttl: 48h               # evict non-main refs this long after last query
  ref_sweep_interval: 10m    # how often the eviction goroutine runs
  max_refs: 10000            # safety cap on in-memory refs
```

## project structure

```
cmd/docket/             main entrypoint
internal/
    trie/                  persistent trie implementation
        trie.go            node types, insert, lookup, subtree traversal
        trie_test.go
    index/                 versioned index (RefIndex, marker registry, delta application)
        index.go
        index_test.go
    collector/             collector interface and implementations
        collector.go       interface definition
        collector_test.go
        pytest.go          PytestCollector: pytest invocation and output parsing
        pytest_test.go
        stub.go            StubCollector: for integration testing
        stub_test.go
        plugin.py          the minimal pytest plugin (embedded via //go:embed)
    gitclient/             clone management, fetch, checkout, diff, ancestry walking
        git.go
        git_test.go
    store/                 delta store interface and postgres implementation
        store.go           DeltaStore interface
        postgres.go        postgres implementation
        postgres_test.go
        memory.go          in-memory implementation (for testing)
        memory_test.go
    blobstore/             blob store interface and implementations
        blobstore.go       BlobStore interface
        s3.go              S3 implementation
        s3_test.go
        memory.go          in-memory implementation (for testing)
        memory_test.go
    server/                HTTP handlers
        server.go
        server_test.go
    config/                config parsing
        config.go
        config_test.go
```

## known limitations

- **dynamic parametrize from non-test modules:** if a test uses `@pytest.mark.parametrize` with values sourced from a non-test module (e.g. `utils.CASES`), changing that module without also touching the test file will not trigger re-collection — unless the test file declares a dep pragma (`# docket(dep): utils.py`). without the pragma, the index will be stale for those tests until the next full snapshot or a manual `POST /index` with `force_full=true`.

- **pytest plugins that dynamically generate tests:** plugins that create test items programmatically (not via standard `test_*.py` files) may not be tracked correctly if their inputs change without a corresponding test file change. same mitigation: dep pragmas or force re-index.

- **collection-time side effects:** if `conftest.py` or test files import modules at collection time that have side effects influencing collection (e.g. registering fixtures conditionally based on environment), the cached collection may not reflect the current environment. the index assumes collection is deterministic given the source files.

- **retroactive drift detection (future work):** periodic full re-indexes could compare freshly-collected node IDs against what the delta chain predicted. any file where collection diverged without the file itself changing indicates a missing dep pragma. this would be emitted as a report/alert to help teams identify unannotated dependencies.

## open questions / future work

- **gRPC:** the prototype uses HTTP+JSON. add gRPC when productionizing, especially if response payloads (1M test node IDs) become a bottleneck — protobuf encoding + streaming would help.
- **authentication:** none for the prototype. add mTLS or token auth before production deployment.
- **multi-repo:** this design assumes a single monorepo. extending to multiple repos would mean multiple clone paths and separate trie instances per repo.
- **cache warming on deploy:** on service restart, the trie must be rebuilt from the blob store snapshot + postgres deltas. for ~1M tests this should take seconds, but worth measuring.
- **branch-aware indexing:** currently we index individual commits. we could also maintain a "latest on main" pointer for convenience.
- **test file detection:** we assume test files match `test_*.py` or `*_test.py`. this should be configurable to match the repo's pytest config.
- **port to rust:** once the prototype is validated, rewrite in rust. the trie and index logic are straightforward to port. the git and subprocess management are similarly mechanical. write a spec from the working go prototype first.
- **additional language collectors:** the `Collector` interface is designed to support go (`go test -list`), rust (`cargo test -- --list`), and other languages. test discovery in these languages is typically fast enough that the caching value is lower, but having a unified index across all languages simplifies CI infrastructure. add new collectors as needed without core changes.
