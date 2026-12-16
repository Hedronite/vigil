# Vigil semantics (v0)

What each field means, how `overall` is built, and which rule lives where. Each rule is stated once. The right-hand column names the fixture under `testdata/summary/` that pins it.

Vigil is a query surface. It combines the verdicts of named **authorities** into one document, `vigil.summary/v0`. It never probes a host, never takes a URL, and never derives severity from raw data.

## 1. Verdicts and `overall`

An authority is a tool that publishes its own verdict document: Simplex's probe and Augur's verdict. `verdicts[]` holds one entry per configured authority: `source`, `state` (`ok`, `stale`, `unavailable`), `severity` as the authority published it (null when unavailable), `reasons[]`, `observed_at` (the authority document's `generated_at`, null when no document could be read). A verdict's `reasons[]` carries Vigil's own codes (`source_stale`, `authority_unavailable`, and the rest of section 4) plus any authority-level reasons the authority publishes, passed through unchanged. Simplex publishes none at top level, so a Simplex verdict carries only Vigil's codes; Vigil does not invent a verdict reason from Simplex's host reasons, which travel in `hosts[].reasons`. Augur publishes its own rollup (`watchdog_missing`, `observability_blind`, `alertmanager_stale` and the rest), which arrives unchanged and comes first; Vigil appends only its own codes after it.

Severity order is GREEN < YELLOW < RED.

**The rule, exactly.** `overall` is the worst severity among the readable verdicts in `verdicts[]`, after three caps and nothing else. The stale cap: a stale verdict counts as at least YELLOW. The missing-authority cap: while any configured authority is unavailable, `overall` is at least YELLOW. The drift cap: while an authority has drifted from Vigil's declaration and the grace window has closed (section 20), `overall` is at least YELLOW. If no authority is readable, `overall` is null.

The schema holds each verdict to its state: `unavailable` has severity null, and `ok` and `stale` always have a severity.

| Rule | Statement | Fixture |
| --- | --- | --- |
| Worst of | `overall` is the worst severity among the readable verdicts, after the caps. With one authority and no cap in play, `overall` is that authority's published severity. With two, it is the worse of the two. | `simplex-green` (one authority, GREEN), `vantage-blind` (one authority, RED), `simplex-yellow-augur-red` (YELLOW and RED give RED) |
| Stale cap | A verdict whose document is not fresh (section 9; `stale_after` defaults to 120s, with a per-authority override) has state `stale` and counts as at least YELLOW. GREEN rises to YELLOW; YELLOW and RED stay. The verdict keeps the severity the authority published and gains the reason `source_stale`; `overall` carries the capped value. So one authority does not always give `overall` equal to its published severity: a stale GREEN gives YELLOW. This is the only change Vigil makes to a verdict. | `simplex-stale-green` (verdict GREEN, `overall` YELLOW) |
| Missing authority | An authority that is absent, unreadable, undecodable or on an unknown major has state `unavailable`, severity null, reason `authority_unavailable`. It leaves the worst-of, and `overall` cannot be better than YELLOW while it is missing. The cause goes in that source's `detail_code` (`source_unavailable`, `schema_major`). | `augur-unavailable` (Simplex green, Augur absent), `schema-major-mismatch` (Simplex on an unknown major, Augur green) |
| Nothing readable | If no authority could be read, `overall` is null. Null is never GREEN. | `all-unavailable` |
| Adding an authority | Adding a configured authority can keep `overall` or make it worse, never better: the worst-of can only rise, and an authority that cannot be read adds the YELLOW floor of the missing-authority cap. | `simplex-yellow-augur-red` (adding a RED Augur to a YELLOW Simplex gives RED), `augur-unavailable` (adding an unreadable Augur to a GREEN Simplex gives YELLOW) |
| Two authorities | Every way Simplex can arrive against every way Augur can arrive, for `overall` and for the exit code: fresh in each colour, stale, unavailable, and a document on an unknown major. | `TestTwoAuthorities` (thirty cells), `augur-unmapped-alert`, `augur-blind-unreachable` |
| Declaration drift | An authority's drift past the grace window raises `overall` to at least YELLOW and never to RED. It changes no severity, and it leaves a null `overall` null. An informational source's drift is listed and colours nothing. | section 20 |
| No second rollup | Vigil does not recompute a host or check result from a primitive. It combines verdicts; it does not re-derive them. | `simplex-yellow-augur-red` |

Both authorities are read from their own `path_ref`: Simplex's probe document and Augur's verdict. A configured `augur` authority that cannot be read is not left out: it is `unavailable` with `source_unavailable` or `schema_major`, so the missing-authority cap applies (tests: `TestSimplexSummaryConfiguredAugur`, `TestTwoAuthorities`). The state is Vigil's own reading of the file, never Augur's opinion of its alert source, so a fresh RED `observability_blind` reads `ok` with severity RED (fixture: `augur-blind-unreachable`). The `augur{}` block is data and colours nothing (test: `TestAugurBlockNeverColours`).

`hosts[]` comes from Simplex alone (`source: simplex`). Augur's per-host alerts live in the `augur{}` block. Vigil never merges the two into one host colour.

## 2. Vantage

`vantage` is carried from Simplex: `id` and `status` (`ok`, `blind`, `unchecked`). A blind vantage means the prober was cut off from the mesh. Simplex reports RED, marks `vantage.status` blind, puts `vantage_blind` on each host's `reasons`, and exits 5. That is a verdict, not an unavailable source: the document is readable, so `overall` is RED and Vigil exits 2. Vigil's exit code is its own, not the producer's. Fixture: `vantage-blind`. When Simplex is unavailable there is no vantage to carry, so `vantage` is omitted; Vigil never invents one. Fixtures: `all-unavailable`, `schema-major-mismatch`.

A pushed Simplex authority may declare 1 to 16 vantages in `authorities[].vantages[]` (`slug` and `token_file`), each with its own token. Each configured vantage is judged on its own document: it has its own row in `sources[]` carrying `vantage`, its own `received_at` and its own freshness, bounded by the authority's `stale_after`. The authority has one verdict in `verdicts[]`: the worst published severity across the readable vantages, state `stale` whenever any configured vantage is stale or missing (a missing vantage adds `source_unavailable`), and `unavailable` only when no vantage is readable. `hosts[]` merges the readable vantages' hosts with the worst severity and unioned reasons. Top-level `vantage` is emitted only when a per-vantage authority has exactly one configured vantage and it is readable; a multi-vantage summary has no single top-level vantage. The optional `matrix{}` block (section 3) is reduced from the fresh vantages' hosts only when at least two vantages are fresh; a single-vantage summary is unchanged.

## 3. Beside `overall`

These never change `overall`, the chip colour, or the exit code, and their status lives in `sources[]` only. That holds for declaration drift too: an informational source on another watch declaration is listed in `declaration_drift` and never colours `overall` (section 20).

| Source | What it adds | Fixture |
| --- | --- | --- |
| Scry | One `sources[]` row and the `scry{}` block from the cluster's status file: counts and reasons only, no node names, no server details. A row is `ok` while the document is current, `stale` past `eff_valid_for` (`source_stale`) or when it leads the clock beyond `skew_budget` (`clock_skew`), and `unavailable` when the file is missing or refused (`source_unavailable`, or `schema_major` on an unknown major) or when a current document observed nothing. Scry is not an authority: it never enters `verdicts[]`, never triggers the missing-authority cap, and never changes `overall`, `hosts[]` or the exit code. | `scry-green`, `scry-red`, `scry-stale`, `scry-unobserved`, `scry-unobserved-fresh` |
| Cubit | `cubit{}` is informational disk data, pushed by each configured host: `cubit{hosts:[...]}` with one entry per host, sorted by slug. An observed host carries `generated_at` and `disk.roots[]` (alias, mode, bytes, success, partial, at most five workspaces by name and bytes, none with an address-shaped or tailnet segment, and cache areas); an accepted document with `observed: false` gives `{host, observed: false, generated_at}`, and a host with no testimony gives `{host, observed: false}`. Data only: no severity, no paths, no caps, no `valid_for` and no `declaration`, and it never colours `overall`. | `testdata/cubit/<case>` |
| Matrix | `matrix{}` is Simplex's multi-vantage reduction, present only when at least two vantages on a pushed Simplex authority are fresh. It carries `reducer` (`simplex.matrix/v0`), `reducer_version` (the Simplex module version from the binary's build information, or `unknown`), `quorum`, sorted `vantages[]`, `hosts[]` with per-fabric counts, and `findings[]` drawn from `partition`, `quorum_short`, `fabric_split` and `self_partitioned`. It is data only: findings, `self_partitioned` included, never change `overall`, a verdict's severity or an exit code. Single-vantage summaries omit the block, so their bytes are unchanged. | `multi-vantage` |
| Grafana | A source. Down means `sources[]` shows it down and nothing else moves. | `grafana-down` |
| Prometheus | Named queries and targets for the CLI. Not an input to `overall`. | n/a |
| Signals | Ephemeral records from authenticated callers. | `signal-present` |

A source joins `verdicts[]` only if it ships a document with its own heartbeat and freshness and is ruled to count.

## 4. Reasons

Authorities own their reason strings. Vigil passes them through unchanged on `hosts[].reasons`, on `verdicts[].reasons` for any authority-level reasons an authority publishes (Simplex publishes none; Augur publishes its rollup), and inside the `augur{}` block. It checks only the shape `^[a-z][a-z0-9_]{0,47}$`, so an upstream addition never breaks it. Vigil's own reasons are `source_stale`, `source_unavailable`, `schema_major`, `clock_skew` (section 9), `authority_unavailable` and `declaration_drift` (section 20). A consumer shows an unknown reason as plain text.

## 5. Exit codes

Codes 0 to 2 are verdicts. Codes 3 and up are errors, and no error path ever exits 0, 1 or 2. Only that split is shared across the family; each binary documents its own table.

| Code | Meaning |
| --- | --- |
| 0 | verdict GREEN |
| 1 | verdict YELLOW (a stale source is at least this) |
| 2 | verdict RED |
| 3 | usage or configuration error |
| 4 | source unavailable or backend unreachable |
| 5 | auth, startup or bind failure |
| 6 | internal error (panic recovered) |

The table is `internal/exitcode.Table`; a test fails if this page and the code disagree. Each summary golden carries its expected code in `expected_exit`. That is always Vigil's code, never the producer's: `vantage-blind` is 2 while Simplex exited 5, and `simplex-yellow-augur-red` is 2 while Simplex exited 1.

## 6. Routes and auth (`vigil serve`)

| Route | Auth |
| --- | --- |
| `GET /healthz` | none; returns `{"status":"ok"}` only |
| `GET /v0/summary`, `/v0/hosts`, `/v0/hosts/{id}`, `/v0/sources`, `/v0/history` | read token |
| `GET` / `POST /v0/signals` | read token for GET; signal token for POST |
| `POST /v0/testimony/{source}` | some push token before anything is said about `{source}`, then the testimony token for `simplex` or `augur` (or for a Simplex authority with `vantages[]`, that vantage's own token), or the host's own token for `cubit` (section 9) |

There is no `/v0/query`, no `/v0/queries`, and no route that takes a URL, a selector or PromQL. Every non-200 is a `vigil.error/v0` document, and responses are JSON only.

- **Bind.** Default `127.0.0.1:10082`. A non-loopback bind needs `--allow-nonloopback` and one explicit address: an IPv4 literal or a bracketed IPv6 literal, with a port. Wildcard binds are always rejected, in every spelling: an empty host; any host made only of `0`, `.`, `:`, `[` and `]` (`0.0.0.0`, `[::]`, `[0::]`, `[::0]`, and the zero-padded and fully expanded forms); and the IPv4-mapped unspecified address in any spelling (`[::ffff:0.0.0.0]`, `[::ffff:0:0]`, any case). At runtime a wildcard `listen` exits 5 and names the address, wherever it came from: the config file or any flag. The `listen` key in `vigil.config.v0` also rejects the same set, but that is an authoring and CI check (editors, conformance tests), not an exit path: the binary never runs the JSON Schema. Exit 3 stays for malformed or strictly-decoded config errors. In YAML, quote a bracketed IPv6 value (`listen: "[::1]:10082"`): unquoted, the brackets open a flow sequence and the decoder fails before the schema runs. A bind failure exits 5 and names the address. Port 10082 clears the Prometheus exporter allocations and the Simplex metrics port.
- **Tokens.** The read token (`VIGIL_READ_TOKEN_FILE`) is required on every `/v0/*` route on any bind, so a proxy in front of loopback cannot bypass it. The signal token (`VIGIL_SIGNAL_TOKEN_FILE`) is required for `POST /v0/signals`. The testimony token (`VIGIL_TESTIMONY_TOKEN_FILE`) is required when any authority uses `via: push`, and only for `POST /v0/testimony/{source}`. A pushed Simplex authority with `vantages[]` also loads each vantage's `token_file` through the same token rules; every vantage token must differ from the read, signal and testimony tokens, every Cubit host token and every other vantage token (`token_shared`, exit 5 at start). Facet holds the read token only. Secrets come from paths or the environment, never from argv.
- **Token files.** One rule for every token class, Cubit host tokens included. The token file itself must not be a symlink; parent directories are the operator's. The path is opened once, without blocking on a FIFO; the open descriptor is checked and then read, so the file that was checked is the file that is read. It must be a regular file, mode `0600` or tighter, owned by the user the process runs as, at most 4 KiB, holding at least 32 bytes once the space around the secret is trimmed. A missing file or a refused one exits 5 at start. The refusal of a file that exists names its path and the reason, never the content; a path that cannot be opened is not printed, because it may be a token written where its file's path belongs.
- **Comparison.** Tokens are hashed with SHA-256, then compared in constant time. A missing token and a wrong token get byte-identical 401 bodies with no `WWW-Authenticate` header. Callers send `Authorization: Bearer` with the raw token from the file. The scheme is case-insensitive (RFC 9110) and is followed by exactly one ASCII space; any other framing is no credential and gets the same 401.
- **Unknown routes.** The read token guards every `/v0/*` path, including one no route claims: an unauthenticated `GET`, `POST` or other request under `/v0/` gets the byte-identical 401 before any 404, so a prober cannot tell which paths exist. A caller holding the read token gets `404 not_found`, as does any path outside `/v0/` to a caller with or without a token. `/healthz` stays open.
- **G2 surface.** `/healthz` is open. `GET /v0/summary` matches `vigil summary --json` (and its alias `vigil simplex summary --json`) for the same config, overlay validation and clock. `GET /v0/hosts` returns the summary `hosts[]`; `GET /v0/hosts/{id}` returns one host or `not_found`; `GET /v0/sources` returns the summary `sources[]` only and never dials a backend.
- **History.** `GET /v0/history` returns `vigil.history/v0`: the colour changes the listener saw, newest first, in an in-memory ring of 256 events that never outlives the process and is never persisted. One event is recorded each time `overall`, `simplex` or `augur` changes colour, with `from` and `to` in `GREEN`, `YELLOW`, `RED` or null; the first observation of a subject records `from: null`, and an observation that finds the same colour records nothing. Every document route builds through one shared helper with the injected clock, so all four observe and a request is exactly one observation. Reading the history is not an observation, so the ring grows only from `/v0/summary`, `/v0/hosts`, `/v0/hosts/{id}` and `/v0/sources`. An optional `?limit=N` takes the newest N: a value above 256 is clamped to the ring's capacity, and anything that is not a positive integer is `400 bad_request`. An unauthenticated read gets the same byte-identical 401 as every other `/v0/*` route, and a method that is not GET gets the same 405 as `/v0/summary`. Tests: `internal/history` `TestCapacityEviction`, `TestWraparoundKeepsNewestFirst`, `TestSameInstantKeepsTheLatestObservationFirst`, `TestSnapshotSatisfiesTheSchema`; `internal/server` `TestEveryReadRouteObserves`, `TestUnchangedColourAddsNoEvent`, `TestHistoryLimitQuery`, `TestHistoryUnauthorizedIsTheSame401`.
- **Timeouts.** The listener sets bounded `ReadHeaderTimeout`, `ReadTimeout`, `WriteTimeout`, `IdleTimeout` and `MaxHeaderBytes`. A recovered panic is a 500 `internal` with no stack, and one line on stderr naming the route pattern and the panic's Go type, never its value or anything from the request.
- **Shutdown.** SIGINT and SIGTERM drain the listener and exit 0.
- **Transport.** Plain HTTP; the tailnet carries it. No TLS in v0.

## 7. Named queries

`vigil prom query <name> [--host <slug>]` runs a query from `queries[]` in the config. Free-form PromQL exists nowhere: not on the CLI, not on a route.

- **The name is the only handle.** It must match the shape of a configured name (`^[a-z][a-z0-9_]{0,47}$`). A URL, a selector or an expression in its place is a usage error, exit 3, before any file is read. Test: `TestURLShapedArgumentsExitUsage`.
- **One placeholder, one literal.** `--host` takes a slug, and the only substitution is the exact text `{{.host}}`, replaced by the first instance label the overlay lists for that slug (section 17): the backend holds instance labels, not slugs. Vigil replaces that text and runs no template engine. A slug the overlay does not list is exit 3 (`unknown_host`). Tests: `TestHostPlaceholderTakesTheFirstInstance` and `TestB3_HostPlaceholderUsesInstanceMap`. Config validation refuses any other `{{` in an `expr`. Fixture: `testdata/config/invalid/expr-second-variable.yaml`.
- **`--host` is checked before it reaches an expression.** It must be a slug (`^[a-z][a-z0-9-]{0,31}$`) that is listed in the overlay's `hosts[]`. No slug is built in, so a slug the overlay does not list is exit 3, the same as any other unknown value. An unchecked value would let a caller write PromQL through a label matcher.
- **The expression and the flag must agree.** An `expr` that names `{{.host}}`, run without `--host`, is exit 3 with the code `missing_host`. `--host` given to an `expr` with no placeholder is exit 3 with the code `unexpected_host`. There is no fan-out in V1: one run asks about one host or about the whole expression, never about every host in turn.
- **Instant queries only.** The request carries `query`, `time` (the pinned clock when `--now` is set), `timeout` and `limit`.
- **Deadline.** 5s by default and 10s at most, set per query in config as `5s` to `10s`. It is sent as the API `timeout` parameter and enforced by a client deadline. A longer value is refused at load. Fixture: `testdata/config/invalid/timeout-too-long.yaml`.
- **Series cap.** `max_series` defaults to 200 and may not exceed 200 (the config refuses a higher value). The request asks for `max_series + 1`, so a result that exceeds the cap is detected and fails as `series_cap`. Fixture: `testdata/config/invalid/max-series-too-high.yaml`.
- **An empty result is an answer.** A query that matches no series exits 0 with `series: []`. It is not an error and carries no detail code; `no_series` belongs to sources whose data is expected but absent.
- **Warnings.** Any `warnings` in a Prometheus answer fails the call as `query_warnings`. Neither a cap nor a warning ever produces a partial answer: the command prints nothing on stdout.
- **A rejected expression.** Prometheus answers `bad_data` for an expression it will not parse. That is a defect in the config, not in the backend, so it is `query_rejected` and exit 3.
- **No silent failover.** Every result carries `backend` and `vantage`. If the configured backend cannot be reached the command exits 4 and says so; it never asks another.
- **Output labels.** Only `host` and `job` are carried from the returned labels, and only in their scrubbed form (section 13).

Tests: `internal/promclient` `TestQueryRules` has one case for each rule above (a missing host, an unexpected host, an unknown host, a plain answer, an empty answer, a dotted sample value, a value that is not a number, the special values, the series cap, warnings, `bad_data`, a backend timeout, a refused redirect, the ignored proxy variables, the body cap and an unset backend). Recorded answers live in `internal/promclient/testdata/prom/`: `query-plain.json`, `query-empty.json`, `query-special-values.json`, `query-series-cap.json`, `query-warnings.json`, `query-bad-data.json` and `query-timeout.json`. The command layer is pinned by `TestPromQueryJSON` and `TestPromQueryHostRules` in `cmd/vigil`.

## 8. Signals

A `vigil.signal/v0` is ephemeral and arrives only by authenticated `POST /v0/signals` with the signal token. `GET /v0/signals` with the read token returns the live (unexpired) entries as a JSON array; each non-200 is `vigil.error/v0`.

- `severity` is `info` or `notice`, never GREEN, YELLOW or RED, so no reader mistakes a signal for a verdict. Unknown JSON fields, a client-supplied `id` or `created_at`, or a body over 4 KiB yields `invalid_signal` or `body_cap`.
- `note` is at most **280 bytes** (not runes), with no C0, DEL, C1 (`U+0080`–`U+009F`), Unicode format characters (`Cf`, which includes the zero-width and bidirectional controls), `U+FEFF` or U+2028/U+2029. `ttl` in the request may be absent (default 5m) or outside 60s–1h and is clamped before storage. `created_at` and the lowercase 32-hex `id` are assigned from the server clock and CSPRNG on accept.
- The store is a 256-entry in-memory ring, overwritten in place when full, pruned on read and on a one-minute timer, never persisted. Rate limit: 10 POSTs per second per remote IP; loopback is exempt. Over the limit: `rate_limited` (429).
- Signals never change `overall`, `verdicts[]` or `sources[]`. A flood of them leaves a `GET /v0/summary` byte-identical. Fixture: `signal-present`.

## 9. Testimony (push)

`POST /v0/testimony/{source}` accepts a witness document with the **testimony token only** for an authority, with that host's own token for `cubit`, or with a Simplex vantage's own token when the pushed Simplex authority configures `vantages[]`.

The route authenticates before it looks at `{source}`, in this order:

1. The bearer is compared with the testimony token, with every Cubit host token and with every Simplex vantage token. A caller who holds none of them — no credential, a wrong one, the read token or the signal token — gets the byte-identical G2 401 for every source name, configured or not.
2. A caller who holds a push token is then answered about `{source}`. It must name a configured `via: push` source: an authority (`simplex`, `augur`) or the `cubit` source. `scry`, an unconfigured name, or a `file` source gets **404** `unknown_source` with the same error body.
3. The token must be the route's own. A Cubit host token on an authority route, a vantage token on another authority's route, or the testimony token on the `cubit` route, gets the same 401.
4. On the Cubit route the token selects the host: a document whose `host` differs from the token's host is **403** `host_mismatch`.
5. On a Simplex route for an authority with `vantages[]`, the token selects the vantage, strictly from the token and never from a URL path segment. The generic testimony token does not open this per-vantage route, and a document whose `vantage.id` differs from the token's vantage is **403** `vantage_mismatch` before the store is touched. Each vantage is stored under its own key `simplex/<vantage>` with its own `received_at`, and its projection is stored at accept.

The body is capped at **4 MiB** before decode (`server.MaxTestimonyBytes`); over the cap is **413** `body_cap`. Decode is strict and uses the source's own reader (`simplexdoc.Decode`, `augurdoc.Decode`); an unknown major is **400** `schema_major`, and a malformed body, or one the vendored schema refuses, is **400** `source_unavailable`. Member names match exactly and appear once; a member the contract does not name is ignored, because the documents change additively, so a refusal applies to the members Vigil reads and never to a member it has never heard of. A `generated_at` later than the server clock plus `freshness.skew_budget` is **400** `clock_skew`: a document from the future would take newest-wins and hold the store against every real push until a restart, so it is refused before the store is touched. Refusals leave the in-memory store unchanged. At most two pushed documents are decoded at once: a further push waits for one to finish, and is not decoded if its request ends first.

On accept, `received_at` is the server clock at sighting (injectable in tests). A pushed `generated_at` may not lead the server clock by more than `freshness.skew_budget`, as above; a document that is merely old buys no extra life, and the freshness rules in section 10 are unchanged. The store is in-memory, newest-wins per source, keyed by `generated_at`. The same `generated_at` with the same body is **idempotent** (202, same receipt). An older `generated_at`, or the same `generated_at` with a different body, is **409** `stale_testimony` and does not overwrite. Success is **202** with `vigil.receipt/v0` (`apiVersion`, `source`, `generated_at`, `received_at`).

While `vigil serve` runs, a `via: push` authority is read from that store: Simplex's probe document or Augur's verdict, through the same freshness rules, with the block projected from it. A per-vantage Simplex authority reads each configured vantage's `simplex/<vantage>` entry independently. With no testimony yet the authority is `unavailable` with `source_unavailable`; for per-vantage Simplex each configured vantage gets its own unavailable row, with no `matrix{}`. Stored testimony ages to stale by the usual rules; declaration drift uses the grace window opened at process start (section 21). A one-shot `vigil summary` never opens the listener and still reports push authorities `unavailable`, with one row per configured vantage.

Tests: `internal/server/testimony_test.go`, `internal/server/testimony_augur_test.go`, `internal/server/testimony_vantage_test.go`, `cmd/vigil/serve_testimony_test.go`, `cmd/vigil/serve_augur_test.go`, `cmd/vigil/serve_vantage_test.go`.

## 10. Transports and freshness

- Vigil reads each `via: file` authority's document from `path_ref` (4 MiB cap, unknown fields ignored). A `via: push` authority is filled from the testimony store when `vigil serve` is running; a one-shot `vigil summary` reports it `unavailable` with `source_unavailable` and never opens a path for it. It never runs the authority and never reads Simplex's `/metrics`.
- A one-shot run reads each file once. A serving run answers as if it had just read each file too, and does less when it can. It leaves a file closed while its device, inode, size, modification time and change time are the ones it saw last, so a rewrite, a rename, a `chmod` or a restored modification time are each seen. While either time is within a second of when it was looked at, the file is read on every request, because two writes in one timestamp tick can look alike. A file is decoded only when its bytes differ, once for all the requests that arrive together. A pushed document is decoded once, when it is accepted. None of this changes what a summary says: freshness is judged on every request.
- The writer publishes by temp file, fsync and atomic rename, and keeps the last good file if a run fails. Vigil ages that file into `stale`.
- `received_at` is Vigil's own clock when it first saw a document with a new pair of `generated_at` and body digest; a file that does not change keeps it and ages. A serving run holds one sighting for each configured source and host, so a document that is replaced and later written back is sighted anew; its age by `generated_at` is unchanged. A one-shot read has no memory, so it takes the file's modification time, never later than now.
- A document is fresh only while both hold: `now - received_at <= eff_valid_for` and `now - generated_at <= eff_valid_for + skew_budget`. `eff_valid_for` is the smaller of the document's `valid_for` and `stale_after`, or `stale_after` when the document has no `valid_for`. Configuration can shorten a producer's promise and never extend it, and a producer clock that runs ahead buys no extra life.
- `clock_skew` is reported for a source when `received_at` and `generated_at` differ, in either direction, by more than `freshness.skew_budget` (default 10s). It is information: it never makes a stale document fresh and never colours `overall` by itself. It rides in that authority's `verdicts[].reasons`; a source row with state `ok` has no `detail_code`, so the row shows it only as the gap between `observed_at` and `received_at`.
- **A `stale` Scry or Cubit row names one ground, and the lead is checked first.** A document whose `generated_at` leads `received_at` by more than `skew_budget` reads `stale` with `clock_skew`, even when it is also past its life. `source_stale` is named only for a document that does not lead and is too old. The row is `stale` either way; this order is the contract.
- Simplex, Augur, Scry and Cubit all arrive this way. A pushed Simplex authority with `vantages[]` holds one document per configured vantage, keyed by `simplex/<vantage>`; each vantage keeps its own `received_at` and is judged against its own age bound, and only fresh vantages contribute rows to `matrix{}`. A pushed `cubit` source holds one document per configured host, keyed by the host the token selected; the store keeps at most one document per host, newest-wins, and a one-shot `vigil summary` reports every Cubit host `unavailable` with `source_unavailable`. Each pushing host's Cubit config must set `host:` to the Vigil slug (`^[a-z][a-z0-9-]{0,31}$`): a document with no `host`, or one whose host does not start with a letter, is refused as unavailable. Decode checks the members Vigil reads, not every member of the vendored schema: a refusal applies to a host, a root, a workspace or a cache that Vigil uses, and an unread member is ignored. A configured `sources[]` entry with id `scry` is read from its `path_ref`, as an authority's file is, and follows the same freshness rules as an authority, and `vigil serve` remembers its sighting the same way. Vigil stays exec-free and holds no cluster credentials.
- The Simplex writer publishes its document on every exit that carries a verdict or a blind vantage: 0, 1, 2 and 5. It never writes on 3 (configuration error) or 4 (I/O error); with no file there is nothing to read, so Vigil reports that authority `unavailable`. The vendored Simplex fixtures show it: `testdata/simplex/config-error` (exit 3) and `testdata/simplex/io-error` (exit 4) hold an `exit` file and no document; every other case holds both.
- The writer of record is `simplex serve --out PATH`, which rewrites the file every interval (default 30s, well inside Vigil's 120s `stale_after`). The fallback is a timer that runs `simplex check --json --out PATH`.
- Prometheus and Grafana are queried live and have no freshness bound; their state is `ok` or unreachable.
- Vigil queries the secondary Prometheus on the vantage host only. The primary's liveness reaches it through a named query on the peer series.

## 11. Versioning

Every document carries an `apiVersion`: `vigil.summary/v0`, `vigil.signal/v0`, `vigil.receipt/v0`, `vigil.error/v0`, `vigil.config/v0`, `vigil.overlay/v0`, `vigil.sources/v0`, `vigil.targets/v0`, `vigil.query/v0`, `vigil.health/v0` and `vigil.validate/v0`. Inside `v0` the change rule is additive: a field may be added, and never removed, renamed, re-typed or given a new meaning. Anything else needs a new major. A reader ignores fields it does not know, and refuses a major it does not know.

From V3 onward, `vigil.summary/v0` is **stable**: only additive changes within v0 are permitted, recorded here and in the summary schema description. `vigil.sources/v0` references `$defs/source` in the summary schema rather than copying it (section 3). A consumer that compiles `vigil.sources/v0` must register the summary schema as well as the sources schema, because the row shape is resolved through that `$ref`.

The one change V5b makes to `vigil.summary/v0` is `cubit{}`: the open placeholder becomes a `$ref` to a closed `$defs/cubit`, `$defs/source` gains an optional `host` (required when `kind` is `cubit`), and `$defs/scry`'s "Reserved sketch" sentence is replaced by the sentence it meant. Nothing else in the file changes. Scry and Augur each vendor these bytes; G5 re-vendors this result into both after it merges, changing nothing else there. The shape is the projection of Cubit's `cubit.scan/v0`, whose schema is vendored at `schema/cubit.scan.v0.schema.json` with the oracle pairs under `testdata/cubit/`.

V6 makes the last change to `vigil.summary/v0` before the first tag, within the major. It adds only limits Vigil's own readers hold: `maxItems` on `cubit.hosts` (16, the most a pushed source may configure), `disk.roots` (64), `caches` (7, one per kind) and `scry.reasons` (22, every code Scry's table holds), beside the five on `top`; and the two `not` patterns on a workspace name now apply to each `/`-separated segment (section 20). No document Vigil produced before stops validating except one carrying a name the per-segment rule drops. Scry and Augur each re-vendor these bytes.

The optional top-level `matrix{}` block is an additive field within v0: it is closed at every level through `$defs/matrix`, `matrix_host`, `matrix_fabric` and `matrix_finding`, carries no `apiVersion` member (its `reducer` constant is `simplex.matrix/v0` and `reducer_version` names the Simplex module from build information), and is present only when at least two vantages are fresh. Existing summaries without it stay byte-identical, and its `findings[]` are data only and never recolour `overall`, including `self_partitioned`.

The `augur` property is the one narrowing v0 announced, and it is now frozen: at V5a it became a `$ref` to `augur.vigil-block/v0`, vendored byte for byte as `schema/augur.vigil-block.v0.schema.json` (section 20). `scry{}` kept its shape from `bb9e3a9`: V5c reads a Scry file into a property that was already closed, so the summary schema keeps its bytes and scry and augur keep their pinned copies. V5b replaced its "Reserved sketch" description, and V6 adds the cap on `reasons`. The block is data only. It carries no status, it never changes `overall`, `hosts[]` or an exit code, and because it is optional every document without it stays byte-identical. A consumer that compiles `vigil.summary/v0` must register the vendored block schema too, for the same reason as the sources schema; the two vendored Augur schemas keep the `$id` of the repository they come from, and neither is fetched.

- Vigil reading an authority document on an unknown major treats that authority as `unavailable`: severity null, reason `authority_unavailable`, `detail_code` `schema_major`. The caps in section 1 then apply. Fixture: `schema-major-mismatch`.
- A consumer of `vigil.summary` (Facet, an agent) refuses a summary on an unknown major instead of guessing at its fields.
- The Vigil schemas under `schema/` are the contract: `vigil.summary`, `vigil.signal`, `vigil.receipt`, `vigil.error`, `vigil.config`, `vigil.overlay`, `vigil.sources`, `vigil.targets`, `vigil.query`, `vigil.health` and `vigil.validate`, each at `v0`. `simplex.probe.v0.schema.json`, `augur.verdict.v0.schema.json`, `augur.vigil-block.v0.schema.json`, `scry.status.v0.schema.json` and `cubit.scan.v0.schema.json` beside them are vendored copies of Simplex's, Augur's, Scry's and Cubit's own contracts, not Vigil documents: `scripts/check-vendor.sh` holds each to its `SOURCE` and to the bytes at the pinned upstream commit. A conformance test validates every fixture against them, and the binary never runs the schema validator.
- Two pairs are held together by the schemas. A health document or a source row with state `ok` has no `detail_code` (absent or null), and an `unavailable` one names a code; a `stale` row names `source_stale` or `clock_skew` (section 10), because a row is stale for its age or for a clock that leads. Every slug in a Vigil document starts with a letter, as in config and on the command line. Tests: `internal/schematest` `TestHealthStateDetailCoupling`, `TestSourceStateDetailCoupling`, `TestVerdictStateSeverityCoupling` and `TestDocumentSlugsStartWithALetter`.

## 12. Configuration

`vigil.config/v0` is YAML and strict. The schema `schema/vigil.config.v0.schema.json` is the key list: an unknown key at any level is refused, and so is an unknown `apiVersion` major. Both are configuration errors, exit 3. Fixtures: `testdata/config/invalid/unknown-key.yaml` and `testdata/config/invalid/wrong-major.yaml`.

The top-level keys are:

| Key | Meaning |
| --- | --- |
| `apiVersion` | required; `vigil.config/v0` |
| `authorities` | required, at least one: `simplex` or `augur`, each with `via` (`file` or `push`, default `file`). A `file` authority requires `path_ref`; a `push` authority forbids it and reads testimony from the in-memory store when `vigil serve` is running (G4). Optional `stale_after` per authority. A `simplex` `via: push` authority may declare `vantages[]` of 1 to 16 `{slug, token_file}` entries (`slug` matches `^[a-z][a-z0-9-]{0,31}$`); `vantages[]` is refused on `file` or `augur` authorities, duplicate slugs are a usage error (exit 3), and a token shared with any other token is a startup error (`token_shared`, exit 5). |
| `listen` | the bind address (section 6) |
| `backends` | named backends, each an `id`, a `kind` (`prom` or `grafana`) and an optional `vantage` slug (section 17); duplicate ids are refused |
| `sources` | informational documents. `scry` is read from `path_ref`; `via: file` is its default and may be written out. `cubit` is either a file (`via: file`, `path_ref`) or push testimony from 1 to 16 hosts (`via: push`, `hosts[]` of `slug` and `token_file`; `path_ref` is forbidden; an optional `stale_after` in whole seconds, default 900s, bounds the rows, and each host is a Vigil slug of at most 26 characters because a drift witness is `cubit-` plus the host) |
| `queries` | named queries (section 7) |
| `freshness` | `stale_after` (default 120s), `skew_budget` (1s to 300s, default 10s) and `declaration_grace_s` (whole seconds, 0 to 86400, default 240); the loader fills each one left out |
| `tokens` | `read_file`, `signal_file` and `testimony_file` (the testimony write token; required in the schema when any authority uses `via: push`) — token file locations (section 6) |

Named backends and named queries come from config only. No config field takes a URL, an address or a selector: a backend's address lives in the off-repo overlay (`vigil.overlay/v0`), keyed by the backend ids declared here. A locator (`path_ref`, a token file) is an environment reference (`env:NAME`) or an absolute path with no traversal. Fixtures for the refusals: `testdata/config/invalid/no-authorities.yaml`, `authority-unknown.yaml`, `query-url.yaml`, `path-ref-traversal.yaml`.

Tests: `internal/config` `TestConfigFixtures`, `TestRefusals` (a duplicate backend id and a duplicate query name among them), `TestListenSpellings`, `TestDefaults`, `TestFreshnessDefaults`, `TestFreshnessRefusals` and `TestBind`, and `FuzzConfig`. In `cmd/vigil`, `TestWildcardListenIsStartupFailure` shows a wildcard listen stops a backend command with exit 5 before any call, and `TestConfigErrorsDoNotEchoValues` and `TestConfigFailureNeverEchoesAHostileField` show the loader's own text, which can quote a value, never reaches stderr.

## 13. Backends and the bounded client

A backend is a named thing Vigil asks questions of: Prometheus or Grafana at V1. Its name and kind come from config; its address comes from the off-repo overlay (section 17). All HTTP to a backend goes through `internal/httpx`, and nothing else in the tree may import `net/http`. There is one client per backend id for the life of the process (`httpx.ForBackend`), so every caller of a backend shares one limiter; the first configuration for an id wins, and a configuration that fails to build is not remembered. The rules live in that package so no caller can loosen them:

- **GET only.** The client has no method parameter and sends no body. The URL is the overlay's base address plus a path fixed in code plus encoded parameters; a caller cannot hand in a URL. A path with a query, a fragment, a dot segment or any character outside the unreserved set is refused.
- **No redirect is followed.** Any 3xx answer is the error `redirect_refused`, and the target of the redirect is never contacted.
- **No proxy.** The transport has no proxy function, so `HTTP_PROXY`, `HTTPS_PROXY` and `NO_PROXY` are ignored.
- **A deadline on every call.** 5s by default, 10s at most. It covers waiting for a slot, the call and the body read, and passing it is `timeout`.
- **A body cap on every call.** 8 MiB for Prometheus, 16 KiB for Grafana. A body over the cap is `body_cap`, whether it declared its length, streamed without one, or arrived compressed (the cap applies after decompression).
- **Two calls in flight per backend.** A third waits for a slot, inside its own deadline. The limit belongs to the backend id, not to a client value: a command that built a client per call would get a limiter per call, so `ForBackend` hands every caller the same one.
- **Errors carry a code and nothing else.** The detail code is `unreachable`, `timeout`, `body_cap`, `redirect_refused` or `http_status`. The text of the underlying error holds the URL, so it is dropped.

Two guards keep the rule from eroding. depguard rejects `net/http`, subpackages included, in every non-test file outside `internal/httpx` and `internal/server`; `scripts/depguard-selftest.sh` plants each case. `TestNoListenerBeforeV3` parses every non-test Go file except `internal/server` and fails on a listener or a server, so V1 can dial out and cannot listen. V3 relaxes that test on purpose for the serve package only.

The V1 detail codes live in `internal/reasons.Detail`: `unreachable`, `timeout`, `body_cap`, `redirect_refused`, `http_status`, `series_cap`, `query_warnings`, `query_rejected`, `not_health`, `no_series`, `missing_host` and `unexpected_host`. They appear in `sources[].detail_code` and as the `code` of a `vigil.error/v0`. They are never an address, a URL or text copied from a backend.

Tests: `internal/httpx` `TestRedirectsRefused`, `TestProxyEnvironmentIgnored` (every proxy variable set, and a non-loopback logical host, because the standard library never proxies loopback), `TestBodyCap`, `TestBodyCapWithoutContentLength`, `TestBodyCapRejectsDeclaredLengthEarly`, `TestBodyCapStopsReading`, `TestBodyCapAppliesAfterDecompression`, `TestDeadlineOnSlowHeaders`, `TestDeadlineOnSlowBody`, `TestClientDefaultDeadline`, `TestTwoInFlight`, `TestDeadlineCoversWaitingForSlot`, `TestSlotReleasedAfterFailure`, `TestInvalidBase`, `TestInvalidPaths`, `TestErrorsNeverCarryAddresses` and `TestCeilings`. The shared limiter has its own: `TestForBackendSharesOneSemaphorePerID`, `TestForBackendDoesNotShareAcrossIDs`, `TestForBackendFirstConfigWins`, `TestForBackendIsSafeForConcurrentUse`, `TestForBackendDoesNotRememberFailures` and `TestForBackendKeepsTheClientRules`. Each backend package proves it uses the shared limiter with a `TestInFlightBound` of its own (`internal/promclient`, `internal/grafana`, `internal/sources`): three concurrent calls reach the wire two at a time. `FuzzBase` and `FuzzPath` fuzz the address and path rules.

## 14. What `prom targets` and `prom query` may print

An address never reaches stdout. A Prometheus target carries several (`scrapeUrl`, the `instance` label, `lastError` text, discovered labels), so Vigil decodes only what it can publish:

- `prom targets` reads `labels.instance`, `labels.job`, `health` and `lastScrape` and nothing else. The decoder has no field for `scrapeUrl`, `lastError` or `discoveredLabels`, so they cannot be printed by mistake.
- `instance` becomes a slug through the overlay's `hosts[]` (section 17). An instance with no match prints as `unmapped`, even when the query was run with `--host`; the raw value is never shown.
- `job` passes only if it has the shape of a slug. Any other value prints as `redacted`.
- `health` and `lastScrape` pass in their schema shapes: a lowercase health word and an RFC 3339 time.
- `prom query` carries `host` and `job` from the returned labels, by the same two rules, and a sample `value` that must be a number as Prometheus reports it (a decimal, an exponent, `NaN` or an infinity). `vigil.query/v0` bounds that string at 512 characters, above the 327 of the longest float64 written in plain decimal (`TestQueryValueLength`). A label other than those two is dropped.

The schemas back the rules from the other side. `vigil.targets/v0` and `vigil.query/v0` give `host` the slug pattern and `value` the number pattern, so a document that carries an address or a name in those fields does not validate. Fixtures: `testdata/targets/invalid/job-address.json`, `testdata/query/invalid/value-address.json`, `value-name.json` and `value-url.json`.

Tests: `internal/promclient` `TestTargetsMapping` and `TestTargetsMappingRules` plant a `.ts.net` name and an address-shaped instance in the answer and check that neither reaches the document, with the recorded answers `internal/promclient/testdata/prom/targets-mixed.json`, `targets-empty.json` and `targets-not-success.json`. `TestQueryRules` covers the query labels and values. `internal/schematest` `TestV1DocumentDrift`, `TestQueryValueShape` and `TestFixturesValidateAsLabelled` pin the schemas, and `internal/render` `TestTablesPrintOnlyWhatTheDocumentHas` pins that a table never prints a field the document lacks. In `cmd/vigil`, `TestPromTargetsJSON` and `TestPromTargetsTable` check the real stdout for an address, a `scrapeUrl`, a `lastError` and a `discoveredLabels` field.

## 15. Grafana health

`vigil grafana health` calls `GET /api/health` on the named Grafana backend, with a 2s deadline and a 16 KiB cap, and follows no redirect. Healthy means all of: status 200, a JSON body, and `database` equal to `ok`. Healthy prints `vigil.health/v0` and exits 0. Anything else is a failure: exit 4, one `vigil.error/v0` line on stderr whose `code` says why, and empty stdout.

| Answer | Code |
| --- | --- |
| a login page, or any body that is not JSON | `not_health` |
| JSON whose `database` is not `ok` | `not_health` |
| a redirect (a login redirect is the usual one) | `redirect_refused` |
| any other status | `http_status` |
| no answer in 2s | `timeout` |
| connection refused or reset | `unreachable` |
| a body over 16 KiB | `body_cap` |

A login page is not health. Grafana is a source, never an authority. The command fails when Grafana is not healthy, because that is the question it was asked. `vigil sources` asks the same question as part of a listing, so there the unhealthy state is data: the Grafana row says `unavailable` with its detail code, and the command still exits 0. Nothing about Grafana moves `overall`, the chip or the exit code of a summary. Fixture: `grafana-down`.

Tests: `internal/grafana` `TestHealth` (healthy, a database that is down, a login page, an empty body, a server error and a missing path, from `internal/grafana/testdata/grafana/healthy.json`, `db-down.json` and `login-page.txt`) and `TestHealthFailures` (a refused redirect, an oversize body, a slow backend, no address and no backend configured). In `cmd/vigil`, `TestGrafanaHealthHealthy`, `TestGrafanaHealthUnhealthyIsExit4` (every row of the table above, in both `--json` and table form) and `TestGrafanaHealthBackendSelection` (no Grafana backend and two of them are exit 3 before any call).

## 16. The CLI contract

Eight commands exist: `version`, `prom targets`, `prom query`, `grafana health`, `sources`, `validate`, `summary` and `serve`, with `help` generated by the framework. `vigil simplex summary` is the earlier name of `summary`: it is not listed, it is kept through `v0.x`, and it answers byte for byte as `summary` does (test: `TestSummaryAndItsAliasAnswerAlike`). `validate` loads `--config`, and `--overlay` when given, with the same strict loaders the other commands use, and contacts nothing. The global flags are `--config PATH`, `--overlay PATH`, `--json` and `--now RFC3339`.

- **`--json` prints the document alone.** On success, stdout holds one JSON document and nothing else: `vigil.targets/v0`, `vigil.query/v0`, `vigil.health/v0` (only when healthy), `vigil.sources/v0`, `vigil.validate/v0` or `vigil.summary/v0`. Without it the same document is rendered as a table, and a table never shows a field the document lacks. `version` prints one line.
- **`--now` pins the clock.** It is an RFC 3339 time. It sets the `time` of an instant query, `checked_at`, `evaluated_at` and every age in a table, so two runs against the same answers print the same bytes. Anything else is exit 3.
- **Every failure is one line on stderr.** It is a `vigil.error/v0` document, `{"apiVersion":"vigil.error/v0","error":{"code":"...","message":"..."}}`, followed by a newline, and stdout is empty. This holds for usage errors and a recovered panic too (code `internal`). A command's output is held until it succeeds, so a failure part-way cannot leave half a document behind.
- **The `message` is fixed text.** It is written by Vigil, never copied from an argument, a backend or an error: it holds no URL, no address and no token. The one value it adds is the path of a token file that was refused (section 6). The `code` is stable; scripts read the code.
- **No command takes a URL, a selector or PromQL.** A positional argument to a command that takes none, a query name or `--host` of the wrong shape, and a URL in `--config` or `--overlay` are exit 3. Test: `TestURLShapedArgumentsExitUsage`.
- **A verdict is not a failure.** `summary` prints its document and nothing on stderr when it exits 0, 1, 2 or 4. A verdict code never comes without the document: output that cannot be written is exit 6. Tests: `TestSimplexSummaryErrors`, `TestSimplexSummaryUnavailable`, `TestVerdictNeedsItsDocument` and `TestVerdictOf`.
- **Asking for help is a success.** `--help` and `vigil help` print to stdout and exit 0. Running `vigil` or a command group with no subcommand is a usage error.

Tests: `cmd/vigil` `TestUsageErrorsNeverExitAsVerdict`, `TestURLShapedArgumentsExitUsage`, `TestValidArgumentsReachTheHandler`, `TestHandlerErrorsMapToExitAndCode`, `TestUnknownHandlerErrorIsInternalAndSilent`, `TestPanicExitsInternalWithOneJSONLine`, `TestHelpIsASuccess`, `TestHelpAndErrorsDoNotEchoArguments` and `TestCommandSetIsExactlyThePublished`. `validate` is covered by `TestValidateCommand` and `TestValidateContactsNoBackend`. Each validates the stderr line against `schema/vigil.error.v0.schema.json`. `FuzzCLIArgs` feeds arbitrary arguments to the command tree and checks what each handler receives: a success hands over only a query name and a host slug of the right shape and file names that are not URLs, a usage error never runs a handler, and every error line is one of the fixed texts. `TestPromTargetsJSON`, `TestPromQueryJSON`, `TestGrafanaHealthHealthy` and `TestSourcesRowsAreData` validate the real stdout against the document schemas, and run twice with `--now` to show the bytes are the same; `TestNowDefaultsToTheClock` shows the clock is used when `--now` is absent.

## 17. Exit codes for the V1 commands

The table in section 5 holds. Per command, these are the answers:

| Command | 0 | 3 | 4 |
| --- | --- | --- | --- |
| `prom targets` | answered | usage or config | backend unreachable, HTTP error, body cap, timeout |
| `prom query` | answered, including an empty result | usage, config, `missing_host`, `unexpected_host`, `query_rejected` | unreachable, `series_cap`, `query_warnings`, timeout, body cap |
| `grafana health` | healthy; prints the document | usage or config | not healthy or unreachable (`not_health`, `http_status`, `redirect_refused`, `timeout`, `unreachable`); error line, empty stdout |
| `sources` | rendered; an unhealthy or unreachable row is data | usage or config | never |
| `validate` | the files are valid | missing `--config`, invalid config or overlay | never |

`summary` is the command whose exit is a verdict (section 5): 0, 1 or 2 is `overall`, and 4 is a null `overall`, each with the document printed. It exits 3 for usage or config, a missing `simplex` authority included, and 4 with no document when interrupted. It contacts no backend. Tests: `cmd/vigil` `TestSimplexSummaryVerdicts`, `TestSimplexSummaryClock`, `TestSimplexSummaryContactsNoBackend` and `TestSimplexSummaryInterrupted`.

A wildcard `listen` in config is exit 5 for any command that loads the config (section 6). A recovered panic is exit 6. No error path exits 0, 1 or 2: a backend command never produces a verdict.

Tests, by column: exit 0 is `TestPromTargetsJSON`, `TestPromQueryJSON`, `TestGrafanaHealthHealthy` and `TestSourcesRowsAreData`. Exit 3 is `TestPromQueryHostRules` (`missing_host`, `unexpected_host`, `unknown_host`, `unknown_query`), `TestBackendCommandsNeedConfigAndOverlay` and `TestGrafanaHealthBackendSelection`; `query_rejected` is the `bad_data` case in `internal/promclient` `TestQueryRules`. Exit 4 is `TestUnreachableBackendIsExit4`, `TestBackendRedirectIsRefused` and `TestGrafanaHealthUnhealthyIsExit4`. Exit 5 is `TestWildcardListenIsStartupFailure`. Exit 6 is `TestPanicExitsInternalWithOneJSONLine`. That `sources` never exits 4, whatever the backends do, is `TestSourcesRowsAreData`.

## 18. The overlay

`vigil.overlay/v0` is the only place an address exists. It is YAML, strict, and never committed (the scrub fails the tree if one is tracked). It has two keys beyond `apiVersion`:

- `backends[]`: `id` and `address`, keyed by the backend ids declared in config. An address is a scheme, a host, an optional port and optional path segments. Userinfo, a query, a fragment and any `.` or `..` segment are refused. Fixtures: `testdata/overlay/invalid/address-credentials.yaml`, `address-query.yaml` and `address-dot-segment.yaml`.
- `hosts[]` (optional): each `{slug, instances[]}` maps the `instance` labels a backend reports onto one slug. An instance is a host or `host:port` as Prometheus reports it, and it is matched exactly. A host with no instances, or an instance that is a path, is refused. A query's `{{.host}}` becomes the first instance listed for the host. Fixtures: `testdata/overlay/valid/hosts.yaml`, `testdata/overlay/invalid/host-empty-instances.yaml` and `host-instance-path.yaml`.

Config adds one optional key to a backend, `vantage`: the slug of the place the backend is queried from. It is carried in every `prom` result and in the backend's `sources[]` row, so a reader can tell which side of the mesh answered. Fixtures: `testdata/config/valid/vantage.yaml`, `testdata/config/invalid/backend-vantage-not-a-slug.yaml`.

Tests: `internal/config` `TestOverlayFixtures`, `TestOverlayRules` (a duplicate slug and an instance that already maps to another slug among them) and `TestBind`, which refuses an overlay that names a backend the config never declared. `cmd/vigil` `TestOverlayMustMatchTheConfig` shows the same refusal stops a command before any call. Fixtures: `testdata/overlay/valid/minimal.yaml` and `testdata/overlay/valid/hosts.yaml`.

## 19. The sources listing

`vigil sources` lists the configured backends and whether each one answers. It prints `vigil.sources/v0`: one row for each backend in `backends[]`, in config order, and nothing else.

- **A row is the summary's own source shape.** `vigil.sources/v0` references `$defs/source` in the summary schema instead of copying it, so the two cannot drift: `id`, `kind`, `state`, `observed_at`, `last_ok`, an optional `detail_code` and, for a Prometheus backend, `vantage`.
- **How a row is checked.** A Prometheus backend is asked `GET /-/ready`; a Grafana backend is asked the health question of section 14. A healthy answer is `ok` with no `detail_code`. Anything else is `unavailable` with the code that says why: `unreachable`, `timeout`, `body_cap`, `redirect_refused`, `http_status`, `not_health` or `no_address` when the overlay has no address for the backend.
- **A down backend is a row, not a failure.** The command still exits 0, because the question it answers is what is configured and what answers. It never exits 4 (section 16).
- **`last_ok` is null in V1.** Vigil keeps no state between runs, so it cannot say when a backend last answered. `observed_at` is the time of this check, from `--now` when set.
- **Backends only.** The authority rows and the informational rows (Scry, Cubit) are part of `vigil.summary/v0`, whose `sources[]` is the per-source view. This listing covers backends and invents no other row: a document with an authority row does not come from this command.
- **Sources move nothing else.** A row's state is data. It does not change `overall`, the chip or any exit code (section 3).

Tests: `internal/sources` `TestSourcesRows` (both healthy, a backend down as a row state, a missing address and no backends as an empty table) and `TestInFlightBound`. Fixtures: `testdata/sources/valid/backends.json`, `testdata/sources/valid/empty.json` and the invalid cases beside them. `cmd/vigil` `TestSourcesRowsAreData` runs four mixes of up and down backends, checks each output against `vigil.sources/v0`, `last_ok`, the vantage and the absence of any address, and `TestSourcesTable` checks the table. Goldens: `testdata/render/sources-backends.txt` and `sources-empty.txt`.

## 20. Fixture index

`testdata/summary/<case>/` holds `document.json` and `expected_exit`. A golden carries an `augur{}` block exactly when an Augur document was readable there; the block is the projection of a vendored case (section 20 below), never typed by hand.

| Case | `overall` | Exit |
| --- | --- | --- |
| `simplex-green` | GREEN | 0 |
| `simplex-yellow-augur-red` | RED | 2 |
| `augur-unmapped-alert` | YELLOW | 1 |
| `augur-blind-unreachable` | RED | 2 |
| `simplex-stale-green` | YELLOW | 1 |
| `augur-unavailable` | YELLOW | 1 |
| `all-unavailable` | null | 4 |
| `vantage-blind` | RED | 2 |
| `multi-vantage` | GREEN | 0 |
| `schema-major-mismatch` | YELLOW | 1 |
| `grafana-down` | GREEN | 0 |
| `scry-green` | GREEN | 0 |
| `scry-red` | GREEN | 0 |
| `scry-stale` | GREEN | 0 |
| `scry-unobserved` | GREEN | 0 |
| `scry-unobserved-fresh` | GREEN | 0 |
| `signal-present` | GREEN | 0 |

The last eight are built on `simplex-green` and prove that Grafana, a signal, an Augur block and every Scry state leave `overall` where it was. The Scry goldens cover the four shapes a source row takes: `ok` with a filled block (`scry-green`, `scry-red`), `stale` with `source_stale` (`scry-stale`), `unavailable` from a missing file (`scry-unobserved`, byte-identical since V3) and `unavailable` from a current file that observed nothing (`scry-unobserved-fresh`, whose published reason stays in the block). `augur-unmapped-alert` and `augur-blind-unreachable` are the two-authorship shapes: a fresh YELLOW beside a GREEN Simplex, and a fresh RED `observability_blind` that still reads `ok` (section 1).

`schema-major-mismatch`: the Simplex verdict is `unavailable` with severity null, `observed_at` null and reason `authority_unavailable`; its `sources[]` entry has `detail_code` `schema_major`; Augur is `ok` GREEN beside it; `overall` is YELLOW.

`signal-present` cannot show a signal inside the summary, because the summary has no signals field by contract. Its `document.json` is therefore byte-identical to `simplex-green`, and the directory also holds `signal.json`, a `vigil.signal/v0` document. The assertion is that the summary built with that signal present equals the summary built without it.

`multi-vantage` is the one golden carrying `matrix{}`: two fresh vantages (`edge` and `lab`) over the same three GREEN hosts, one per-vantage `sources[]` row each and no top-level `vantage`. Its `matrix` has `reducer` `simplex.matrix/v0`, `reducer_version` from the build's Simplex module, `quorum: 2`, sorted vantages and hosts, and empty findings; the other seventeen goldens omit the block and stay byte-identical.

### V1 fixture directories

Each directory holds `valid/` and `invalid/` documents, validated against the schema named in the table by `internal/schematest` (`TestFixturesValidateAsLabelled`), and a mislabelled fixture fails it.

| Directory | Schema | What the invalid cases pin |
| --- | --- | --- |
| `testdata/targets/` | `vigil.targets/v0` | an upper-case health word, an upper-case host, an address in `job` |
| `testdata/query/` | `vigil.query/v0` | a missing `value`, an upper-case name, a numeric `value`, and an address, a name or a URL in `value` |
| `testdata/health/` | `vigil.health/v0` | a spaced `detail_code`, a missing `checked_at`, a verdict word as `state` |
| `testdata/sources/` | `vigil.sources/v0` | a missing `sources`, an unknown `kind`, a verdict word as `state` |
| `testdata/overlay/` | `vigil.overlay/v0` | credentials, a query and a dot segment in an address; a host with no instances; an instance that is a path; an unknown key; a wrong major |
| `testdata/config/` | `vigil.config/v0` | the refusals of section 11, including a vantage that is not a slug and a second template variable |
| `testdata/render/` | none | the table goldens for the four backend documents, pinned by `internal/render` `TestRenderGoldens`, and for the summary, pinned by `TestSummaryGoldens` |

Recorded backend answers are not fixtures of Vigil's documents: they sit beside the code that decodes them, under `internal/promclient/testdata/prom/` and `internal/grafana/testdata/grafana/`, and use slugs and `example.invalid` only.

### Vendored Scry cases

`testdata/scry/<case>/` holds `status.json` and `block.json`: byte-for-byte copies of Scry's `testdata/status/<case>.json` and `testdata/vigil/<case>.scry.json`. `testdata/scry/SOURCE` records the upstream repository, the pinned commit and the sha256 of every file. `scripts/check-vendor.sh` compares each copy with the upstream bytes and fails on a changed byte, a missing file, an unlisted file or a missing schema; `internal/schematest` validates every status document against `scry.status/v0` and every block against the summary's `scry` property.

| Case | What the pair pins |
| --- | --- |
| `green` | GREEN, no reasons, every node ready, `readyz_pass` 1 |
| `yellow` | YELLOW `node_not_ready` and `network_unavailable`, one of two nodes ready |
| `yellow-unknown` | YELLOW `node_not_ready` where a node's `Ready` condition is `Unknown`, which is not ready |
| `red` | RED `readyz_failed` and `no_nodes`: no nodes and `readyz_fail` 1 |
| `red-all-unknown` | RED `node_not_ready` with every node unknown, so none is ready |
| `expected-dark` | GREEN `expected_dark` with no `/readyz` block: every count is zero |
| `unobserved-auth` | `observed: false`, `severity: null` and no counts, with `auth_rejected` |
| `unobserved-tls` | the same unobserved shape after `tls_verify_failed` |

The blocks are the oracle: where Scry's page and a block disagree, the block wins, and a change to the mapping updates both.

### Vendored Augur cases

`testdata/augur/<case>/` holds `verdict.json`, `verdict_entry.json` and `block.json`: byte-for-byte copies of Augur's mapping goldens. `testdata/augur/SOURCE` records the upstream repository, the pinned commit and the sha256 of every file. `scripts/check-vendor.sh` compares each copy with the upstream bytes at that commit and fails on a changed byte, a missing file, an unlisted file or a missing schema; `internal/schematest` validates each verdict against the vendored verdict schema, each block against the vendored block schema, and the entry and the block together inside one summary.

| Case | `overall` | What the golden pins |
| --- | --- | --- |
| `blind-unreachable` | RED | `observed: false`, no alerts, no heartbeat and an old `alertmanager_last_ok`; the entry is still `ok`, because the file was readable and current (section 10) |
| `empty-array-watchdog-missing` | YELLOW | an empty alert list with `watchdog_missing` |
| `green-watchdog-only` | GREEN | the heartbeat alone: counted as `expected`, never listed |
| `held-only` | GREEN | two held alerts, both counted, none listed |
| `red-escalated` | RED | one raising RED listed beside one expected alert |
| `stale-source` | YELLOW | `alertmanager_stale` and `watchdog_missing`, one raising YELLOW |
| `suppressed-only` | GREEN | one expected and one suppressed alert, neither listed |
| `truncated` | RED | 61 alerts, 50 listed, `omitted` 10, and the partition still exact |
| `two-replicas-split` | YELLOW | one raising YELLOW carrying its reporting replica |
| `unmapped-host` | YELLOW | a raising alert whose host did not map, published as `unmapped` |
| `unnamed-name` | YELLOW | an alert name that is not an identifier, published as `unnamed` |
| `yellow-one-alert` | YELLOW | the plain one-alert case |

The goldens are the oracle: where Augur's prose and a golden disagree, the golden wins, and a change to the mapping updates both.

### Vendored Cubit cases

`testdata/cubit/<case>/` holds `scan.json` and `block.json`: byte-for-byte copies of Cubit's `testdata/vigil/<case>/` pair at the commit `testdata/cubit/SOURCE` records, where Cubit's own oracle test checks the pair with a reference projection. `schema/cubit.scan.v0.schema.json` is the vendored Cubit scan schema, and `scripts/check-vendor.sh` compares every file with the upstream commit and pins the exact set, as it does for Scry. `internal/schematest` validates each `scan.json` as `cubit.scan/v0`, each `block.json` as a `$defs/cubit` host item, and refuses a summary whose `cubit{}` carries an extra member or a list over its cap, or a workspace name the per-segment rule drops.

| Case | What the pair pins |
| --- | --- |
| `full` | two roots on one host: a workspace root with its workspaces and a cache root with every cache area |
| `partial` | a partial root: `success: true` with `partial: true`, sizes as lower bounds |
| `failed-root` | a root that failed and was never measured: `bytes: 0` and no members, beside a healthy root |
| `unobserved` | `observed: false`: the entry carries the flag and `generated_at`, and no `disk` |
| `top-cut` | seven workspaces: `top` holds five, biggest first, with a tie cut by name |
| `workspace-dropped` | an address-shaped label and a tailnet-shaped label: both in the document, neither in the block |
| `workspace-segment` | an address-shaped or tailnet segment in the first, a middle and the last place of a label, and a quad shape that is no address: all dropped; the numeric near misses and `libs/ts.net` are kept |
| `caches` | two cache roots: `caches` sorted by kind and `top` empty |

A Cubit block is the projection of that document, one host entry per configured host; where Cubit's page and a pair disagree, the pair wins.

## 21. Freshness and declaration fields in the summary

Every field here is optional in `vigil.summary/v0`, so a document without them stays valid.

| Field | Where | Meaning |
| --- | --- | --- |
| `received_at` | each verdict and source | when Vigil first saw the document (section 9), or null when it read none; for a Cubit row, the server clock at the push |
| `valid_for` | each verdict and source | the producer's own value in seconds as published, not `eff_valid_for`; null when the document has none |
| `declaration` | each verdict and source | the digest the witness document carries, or null when it declares none |

A Cubit row stands for the smaller of its `valid_for` and the source's `stale_after` (default 900 seconds, configured on the pushed source; this is `eff_valid_for`), its `observed_at` is the document's `generated_at`, and its `received_at` is the server clock at the push. Its `declaration` is a drift witness only while the row is `ok`, and each host is its own witness named `cubit-<host>` (the subject grammar is a slug, so a slash is not used), so a drifting host is named and its neighbours are not blamed.

A pushed Cubit host is a Vigil slug of at most 26 characters (`^[a-z][a-z0-9-]{0,25}$`), so `cubit-` plus the host still fits a 32-character summary subject slug.

A Cubit document is bounded at decode: at most 64 roots with unique aliases, at most 1024 labelled workspaces per root, and at most one entry per cache kind. A document over any of these is `unavailable` (`source_unavailable`), so one host token cannot make the block echo about 4 MiB. A Scry document is refused the same way over 22 reason codes.

**Per-segment drop.** A workspace label is split at `/`, and the whole label is dropped when any segment is shaped like an IPv4 address (`^([0-9]{1,3}\.){3}[0-9]{1,3}$`) or ends in `.ts.net`. The first rule is a shape, not an address parser: a segment with a leading zero or a number over 255 is dropped too, and a run of four digits, three runs or five runs is not the shape. The root's `bytes` still counts a dropped workspace. The schema's `not` patterns say the same, and `testdata/cubit/workspace-segment` is the oracle.

**Decode memory.** Every document reader (Simplex, Augur, Scry and Cubit) checks list elements as it reads them, and a body at the 4 MiB cap allocates at most 64 MiB in total while it is decoded, accepted or refused.
| `declaration` | top level | Vigil's own configured digest, the reference, or null |
| `declaration_drift` | top level | the comparison below |

The reference is Vigil's own `declaration`, never a majority among the witnesses. Only fresh documents are compared: authorities and informational sources alike. A stale or unavailable one says nothing about what is deployed now.

`declaration_drift` has five fields, all required when it is present:

| Field | Meaning |
| --- | --- |
| `reference` | Vigil's digest, or null |
| `in_grace` | true while the grace window is open: `freshness.declaration_grace_s` seconds from the change of Vigil's own declaration |
| `drifted` | true when a fresh, declared document carries a digest other than `reference`, inside the window or after it. With a null `reference` there is nothing to compare, so it is false |
| `undeclared` | the witnesses whose fresh document has a null digest. They are not drift |
| `by_declaration` | one entry per distinct digest among the fresh, declared documents, the reference's own included: `{"declaration": "sha256:...", "subjects": [...]}`, where `subjects` are witness ids and each witness appears once |

Inside the window drift is a listed fact. Once the window is closed, an authority's drift counts: its verdict gains the reason `declaration_drift` and the drift cap of section 1 applies. An informational source's drift is only listed, in `drifted` and `by_declaration`, and colours nothing; so `drifted` true with `in_grace` false does not by itself mean that `overall` was raised. Drift never gives RED, never changes a verdict's severity, and never turns a null `overall` into a colour.

A one-shot read keeps no record of when Vigil's declaration changed, so it has no grace window: `in_grace` is false.

Tests: `internal/schematest` `TestSummaryFreshnessAndDriftFields` and `TestFreshnessDefaultsMatchTheLoader`; `internal/summary` `TestDeclarationDrift`, `TestFreshness` and `TestNoSecondRollup`.

