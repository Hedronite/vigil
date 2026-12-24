# Changelog

All notable changes to Vigil are recorded here. Vigil follows
[Semantic Versioning](https://semver.org/); while the major version is 0, the
`v0` documents change only by addition.

## [0.3.1]

### Changed

- Graduated to `enforce: hard` in `go-tops.yaml` with the canonical empty
  survivors-only `.go-tops/baseline.json`: 32/32 required Go-TOPS laws pass,
  whole-module mutation is 1,662/1,662 killed (0 explained, 0 unexplained,
  0 `.go-tops/survivors.yaml` entries), and the stress suite tolerates closed
  port reuse and test dial deadlines under `-race -count=10`.
- Completed the Go-TOPS debt burn-down phases named by their merge commits:
  G1 G-47 modernize (`f6b5e85a`) removed all 234 findings across 55 files; G2
  non-G-47 laws burn-down (`148eca10`) cleared 135 findings across 9 laws with
  zero `//nolint` and zero `//tops:ack`; G3 CRAP decomposition (`0e0b01c8`)
  brought the 8 functions over CRAP 10 down to at most 10 without scar-guards;
  G4 mutation burn-down (`ac183ae3`, `44e2a40d`) reduced whole-module mutation
  survivors from 69 to 0 unexplained with 0 `survivors.yaml` entries and
  hardened the stress tests; G5 enforcement (`7c2c5f4e`) graduated the
  repository to `enforce: hard`.
- `vigil.summary/v0`, CLI flags and exit codes 0..6, HTTP `/v0/*`, all 18
  summary goldens, and vendored schemas stay byte-identical to 0.3.0; all
  changes are internal Go-TOPS hardening with no external behavior or contract
  changes.

## [0.3.0]

### Added

- Multi-vantage Simplex testimony and the conditional `matrix{}` block. A
  pushed Simplex authority accepts an optional `authorities[].vantages[]` list
  of 1 to 16 `{slug, token_file}` entries (`slug` matches
  `^[a-z][a-z0-9-]{0,31}$`, only on a `simplex` `via: push` authority; duplicate
  slugs are exit 3). `vigil serve` loads each vantage's token through the shared
  0600 one-open token rules, refuses any vantage token shared with read, signal,
  testimony, Cubit host or another vantage token (`token_shared`, exit 5), and
  accepts `POST /v0/testimony/simplex` per vantage: the token alone selects the
  vantage (never a URL path segment), the generic testimony token cannot open
  that route, a document whose `vantage.id` differs is `403 vantage_mismatch`,
  each vantage is stored under `simplex/<vantage>` with its own `received_at`,
  staleness and projection taken at accept, and every `/v0/*` refusal stays the
  byte-identical 401 with no `WWW-Authenticate`. The summary gains one optional
  top-level `matrix{}` block, closed at every level and carrying no
  `apiVersion`: `reducer` `simplex.matrix/v0`, `reducer_version` from the build's
  Simplex module (or `unknown`), `quorum`, sorted `vantages[]`, `hosts[]` with
  fabrics, and `findings[]` drawn from `partition`, `quorum_short`,
  `fabric_split` and `self_partitioned`. It is emitted only when at least two
  vantages are fresh, per-vantage rows reuse `sources[].vantage`, and `matrix{}`
  and `self_partitioned` never recolour `overall` or the exit code. The 17
  existing summary goldens and single-vantage summaries stay byte-identical;
  `testdata/summary/multi-vantage` is the eighteenth. `github.com/Hedronite/simplex`
  is pinned at `v0.2.0` and listed in
  `docs/versions.md`; `cmd/vigil` still links only its exact four modules on all
  three release targets. The vendored schemas, `docs/semantics.md` and
  `docs/cli.md` describe the new config, route and summary block.
- Re-vendored `cubit.scan/v0` and the `b2-context` oracle pair from
  `Hedronite/cubit` at `9c4e12f9`: the schema adds the `context` resource kind
  and counters, `SOURCE` lists 21 -> 23 files, the schematest expects 23, and
  legacy Cubit summaries stay byte-identical.

## [0.2.0]

### Added

- `watch/`: one Nickel declaration of a whole watch and a Nushell emitter for
  the five witness configs. `watch/law.ncl` holds the shared vocabulary — `Slug`,
  `HostSlug26`, `ClusterAlias`, `Severity`, `Reason`, `Timestamp`, `PosInt`,
  `NonNegInt` — and one `Watch` contract over hosts, clusters, Cubit's roots,
  volumes and memory collector, the Prometheus, Alertmanager, Grafana and Vigil
  endpoints, Augur's holds and the freshness budget of every source. It refuses a
  fraction where whole seconds are required (N1); a slug, alias, port, path or
  timestamp that does not match its contract, a Cubit push host over 26
  characters, port 18080, an Augur default that is not YELLOW or RED, and a
  `path_ref` or `token_file` that is neither `env:NAME` nor absolute (N2); and
  every cross-tool reference that does not line up (N3): `stale_after_s` at least
  twice `interval_s`, every host named by Augur, Cubit or Vigil present in
  `hosts[]`, a Vigil `path_ref` equal to the producer's own output path, an
  announced dark's expiry RFC 3339 UTC, and the 26-character push-host bound.
  `watch/emit.nu` runs `nickel export` once, so a violation exits before it
  creates its output directory; on success it writes `simplex.yaml`,
  `augur-policy.yaml`, `scry.toml` (no nulls: TOML has none), `cubit.yaml`,
  `vigil.yaml` and `manifest.json`, each carrying
  `declaration = "sha256:" + sha256(compact canonical watch)`, with the keys
  sorted recursively so two emits are byte-identical. `watch/examples/world.ncl`
  is one complete synthetic watch on reserved `.invalid` names, and
  `watch/tests/run.nu` proves each N1, N2 and N3 violation fails the export with
  nothing written, then checks the manifest against an independently computed
  canonical hash. The five emitted files are accepted by the real `simplex
  validate`, `augur validate`, `scry validate`, `cubit validate` and `vigil
  validate`, which `watch/README.md` shows how to run.
- `vigil gate`: one `vigil.gate/v0` deciding whether the subjects a caller needs
  are fit and fresh. `--needs` takes `host:<slug>`, `cluster:<alias>`,
  `authority:<id>` and `source:<id>` subjects, repeatable and comma-separated;
  `--max-severity green|yellow` sets the worst colour accepted and defaults to
  `green`; `--require-fresh` (default `true`) fails a subject whose source is
  stale. The evaluator is a new stdlib-only `internal/gate`, and the document has
  `schema/vigil.gate.v0.schema.json` with `testdata/gate/` fixtures: one clause
  per subject with its state, colour, freshness, answer and reasons, and `pass`
  true only when at least one subject was asked about and every clause passes. A
  subject the summary does not name fails with `subject_missing`. The summary is
  read from a live Vigil (`--url-file` with `--token-file`, through
  `internal/httpx`), built from the config (`--config [--overlay]`), or read from
  a saved document (`--from-summary`, opened once without following a symlink
  and capped at 4 MiB): exactly one. `internal/server` exports `LoadReadToken`,
  the reader the gate shares with the listener, so one token is read and checked
  one way. `vigil gate` exits 0 when the gate passes and 2 when it fails, prints
  the document on stdout either way, and 3, 4, 5 or 6 for a usage, availability,
  auth or internal error without ever printing the URL or the token.
- Colour-change history. A serving `vigil` keeps an in-memory ring of 256
  events, one each time `overall` or a verdict source changes colour, and
  answers it on the read-token-authenticated `GET /v0/history` as a new
  document, `vigil.history/v0`, with `schema/vigil.history.v0.schema.json`
  and `testdata/history/` fixtures. An event names the subject, the colour it
  changed from and to, the instant it was observed and the summary that
  carried it; the first observation of a subject records `from: null` and a
  colour that did not change adds nothing. `?limit=N` takes the newest N,
  clamped to the ring's capacity, and anything that is not a positive integer
  is `400 bad_request`. All four document routes now build through one shared
  helper on the injected clock, so each request is one observation and
  `GET /v0/summary` is unchanged byte for byte. The ring is never persisted
  and never outlives the process.

## [0.1.3]

### Added

- The vendored `cubit.scan/v0` schema and ten golden pairs come from
  `Hedronite/cubit` at `cb08f093`: an observed document may carry the
  `go-mod-cache`, `bun-cache` and `npm-cache` root modes and cache kinds.
  `cubit{}` accepts the optional `resources[]` member, ignores it, and keeps
  the roots-only projection; pre-B1 summaries stay byte-identical, and Cubit
  still never colours `overall`, `verdicts[]`, `hosts[]` or an exit code.

### Changed

- The Go toolchain is bumped to 1.27.5 for the standard library `net/http` and
  `encoding/json/v2` security fixes (`GO-2026-7038`, `GO-2026-7049`,
  `GO-2026-7051`, `GO-2026-7052`).

## [0.1.2]

### Added

- Augur's optional alert `target` is carried through: the vendored verdict and
  block schemas and the fourteen mapping cases come from `Hedronite/augur` at
  `4529f508`, `vigil summary --json` projects `augur.alerts[].target` byte for
  byte from the block, and Oculi shows it beside the alert name. A summary
  without a target is unchanged, byte for byte.

### Changed

- `vigil serve` authenticates every `/v0/*` path before it answers 404, so an
  unauthenticated probe of an unknown path gets the same byte-identical 401 as
  a known route; a read-token holder gets `404 not_found`, and `/healthz` stays
  open. The `Authorization: Bearer` scheme is accepted case-insensitively with
  exactly one ASCII space before the token.
- A signal `note` refuses Unicode format characters (`Cf`) and `U+FEFF`, as it
  already refused C0, DEL, C1 and `U+2028`/`U+2029`.
- A `vigil serve` failure before the listener opens says serve did not start; a
  failure after it says serve stopped. Both remain `serve_failed` at exit 5.
- `oculi` clears `UV_DEBUG` alongside `TEA_TRACE` and `TEA_DEBUG`.
- `scripts/fuzz.sh` requires `FuzzCheckAgreesWithTheDecoder`.
- `docs/deploy.md` shows the archive check before `sudo`, `IPAccounting=yes`,
  `ReadOnlyPaths=-/var/lib/simplex -/var/lib/augur`, and `--noproxy '*'` on the
  testimony posts.
- The release gates use Go-TOPS protocol 1.0.0.

## [0.1.1]

### Added

- `oculi`, a read-only terminal view of a running `vigil serve`, as a second
  command in this repository ([docs/oculi.md](docs/oculi.md)). It reads the
  base URL and the read token from two 0600 files, fetches `GET /v0/summary`
  and `GET /v0/signals` and nothing else, refuses a summary or a signal list
  that does not match its schema, names the reason for every failed fetch, and
  puts a STALE banner in place of the colour once an answer is older than
  twice the polling interval. `oculi --once` prints one frame and exits with
  the summary's code. The terminal libraries are linked into `oculi` only.
  `oculi` ships in this release, beside the `vigil` archives.
- The internal HTTP client can send a bearer token, in the `Authorization`
  header only. The requests of the existing commands are unchanged.
- `hack/release.sh` also builds `oculi` for `linux/amd64`, `linux/arm64` and
  `darwin/arm64`, as `oculi_<version>_<os>_<arch>.tar.gz` listed in the same
  `SHA256SUMS`. The `vigil` archives are built as before.

### Changed

- `vigil serve` reports `bind_failed` only when the listener cannot open. Any
  other error that ends it, such as a shutdown that outlives its five-second
  deadline, is now `serve_failed`. The exit code is still 5.

### Fixed

- `docs/performance.md`: the most a reader allocates at the cap is 56.9 MiB for
  Simplex and 57.0 MiB for Augur, and 47.7 MiB for a refused body.
- The backend client tests pass when run repeatedly in one process, and the
  documented limit of two concurrent push decodes is pinned by a test.

## [0.1.0]

The first release.

### The summary

- `vigil.summary/v0`: one document that combines what each authority published.
  `overall` is the worst readable verdict after three caps (stale, missing
  authority, declaration drift); with nothing readable it is null, never GREEN.
- `vigil summary` prints it as a table or as JSON; the exit code is the verdict.
  `vigil simplex summary`, its earlier name, answers byte for byte the same and
  is kept through `v0.x`.
- Authorities: Simplex's probe document and Augur's verdict, each by file or by
  push. Vigil derives no severity of its own.
- Data that never colours: Scry's cluster status and each host's Cubit disk
  scan, with address-shaped and tailnet workspace names dropped.
- Freshness from the document's own promise and Vigil's sighting, `clock_skew`,
  and declaration drift with a grace window.

### The listener

- `vigil serve` on loopback by default; a wildcard bind is always refused and a
  non-loopback bind needs a flag.
- Read, signal, testimony and per-host Cubit tokens, each distinct. A token file
  is opened once and must be a regular file, mode `0600` or tighter, owned by
  the process user, holding at least 32 bytes.
- `POST /v0/testimony/{source}` authenticates before it looks at the source
  name; documents are held newest-wins and projected once.
- `POST /v0/signals` for short-lived notes that change no verdict.
- A recovered panic logs the route and the panic's type only.

### Backends

- Named Prometheus and Grafana backends: `prom targets`, `prom query`,
  `grafana health`, `sources`. No command takes a URL, a selector or PromQL.

### Contracts and limits

- Versioned schemas for every document, with the producers' contracts vendored
  and checked against their sources.
- Every reader is bounded: a 4 MiB body allocates at most 64 MiB in total while
  it is decoded, accepted or refused (the worst shape measured takes 57 MiB).
  Lists the summary echoes have caps. At most two pushes are decoded at once.

### Release

- Reproducible archives for `linux/amd64`, `linux/arm64` and `darwin/arm64`,
  with `SHA256SUMS` and build provenance.
- A README, a deploy guide, a CLI page and measured performance budgets.

Check a download against `SHA256SUMS`, which also lists the bare binaries that
are not published, either for every file you have or for one archive:

```console
$ sha256sum -c --ignore-missing SHA256SUMS                                  # Linux
$ shasum -a 256 -c --ignore-missing SHA256SUMS                              # macOS
$ grep " vigil_0.1.0_linux_amd64.tar.gz\$" SHA256SUMS | sha256sum -c -      # Linux
$ grep " vigil_0.1.0_darwin_arm64.tar.gz\$" SHA256SUMS | shasum -a 256 -c - # macOS
```
