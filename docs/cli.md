# Vigil CLI

One command surface, one document per command. `--json` prints the document
alone on stdout; every failure prints one JSON line on stderr and nothing on
stdout. The human tables are renderers of the same document — no command
invents a second shape, and a table never prints a field the document lacks.

## Global flags

| Flag | Meaning |
| --- | --- |
| `--config PATH` | path to the vigil.config/v0 file |
| `--overlay PATH` | path to the vigil.overlay/v0 file (backend addresses) |
| `--json` | print the document alone on stdout (no table, no decoration) |
| `--now <RFC 3339>` | pin the clock; used by tests and deterministic renders |

`vigil --help` output, captured from the binary (a test holds this block to it):

```
Vigil reads named backends (Prometheus, Grafana) and authority documents
through names in its config. No command takes a URL, a selector or PromQL.

Usage:
  vigil [flags]
  vigil [command]

Available Commands:
  gate        Decide whether the subjects you need are fit and fresh
  grafana     Check the named Grafana backend
  help        Help about any command
  prom        Query the named Prometheus backend
  serve       Listen for vigil.summary/v0 over HTTP
  sources     List the configured backends and their reachability
  summary     Print vigil.summary/v0 from what the mesh published
  validate    Validate config and optional overlay without probing
  version     Print the version, the commit and the Go runtime

Flags:
      --config string    path to the vigil.config/v0 file
  -h, --help             help for vigil
      --json             print the document alone on stdout
      --now string       pin the clock to an RFC 3339 time (tests and deterministic renders)
      --overlay string   path to the vigil.overlay/v0 file (backend addresses)

Use "vigil [command] --help" for more information about a command.
```

Every subcommand accepts the four global flags as global flags and `-h,
--help`; `prom query` adds `--host`. Use `vigil <command> --help` for each
command's own text.

A path value must be a path: a URL-shaped `--config` or `--overlay` value is
a usage error (exit 3). A malformed `--now` is also exit 3.

## Errors

Every failure — usage errors included — is one `vigil.error/v0` JSON line on
stderr:

```json
{"apiVersion":"vigil.error/v0","error":{"code":"backend_unreachable"}}
```

`code` is a stable machine code; `message` is optional human text and never
carries a URL, a token or anything that distinguishes a missing credential
from a wrong one. Codes include `unreachable`, `timeout`,
`body_cap`, `redirect_refused`, `http_status`, `series_cap`,
`query_warnings`, `query_rejected`, `not_health`, `missing_host`,
`unexpected_host`, `missing_config`, `missing_authority`, `interrupted` and
`usage`. Stdout stays empty on every failure. A verdict is not a failure:
`vigil summary` prints its document when it exits 1, 2 or 4.

## vigil version

Prints the binary version, the commit and the Go runtime. A release build
prints its tag; any other build prints `v0-dev`.

```
$ vigil version
vigil v0-dev (commit 1a2b3c4d5e6f, go1.27.4)
```

## vigil prom targets

Lists the active scrape targets of the named prom backend. Table columns, in
order:

| Column | Content |
| --- | --- |
| `TARGET` | scrape slug: the overlay-mapped instance |
| `JOB` | the job label when it has a publishable shape, `redacted` otherwise |
| `HEALTH` | the backend's own health word: `up`, `down` or `unknown` |
| `LAST_SCRAPE` | when the backend last scraped it; `-` when it never did |

The header block above the table carries `BACKEND`, `VANTAGE` and
`GENERATED_AT` from the document. An instance the overlay's `hosts[]` cannot
map prints as `unmapped`. The decoder never reads a scrape URL, a last error
or discovered labels, so an address in those fields cannot reach the output
even by accident.

## vigil prom query <name>

Runs one named query from `vigil.config/v0`. The name is the only handle:
there is no free-form path over HTTP or on the CLI, and `{{.host}}` is the
only template variable. `--host` takes a slug; the expr receives the first
entry of that host's `instances` list in the overlay, so list the label the
backend holds first. The label is inserted as written: inside a `=~` matcher
its dots and brackets keep their regular-expression meaning.

| Flag | Meaning |
| --- | --- |
| `--host SLUG` | a slug the overlay's `hosts[]` defines; `{{.host}}` becomes that host's first instance label |

Placeholder rules, both exit 3 with no backend call:

- the expr has `{{.host}}` and `--host` is absent → `missing_host`;
- `--host` is given and the expr has no placeholder → `unexpected_host`.

Bounds the config enforces, so the docs can promise them:

- instant queries only; a per-query deadline (default 5s, at most 10s) is
  sent to the backend and enforced locally;
- a series cap (default 200; the request asks for one more than the cap) —
  more results fail with `series_cap`, never a truncated answer;
- any warning the backend reports fails with `query_warnings` — never a
  partial answer presented as whole;
- a query the backend rejects (`bad_data` on a configured expr) is
  `query_rejected` and exits 3.

An empty result is not an error: exit 0 with `series: []`.

Table columns, in order:

| Column | Content |
| --- | --- |
| `HOST` | the series' mapped host slug |
| `JOB` | the publishable job label; the column exists only when some series carries one |
| `VALUE` | the sample exactly as Prometheus reports it: a decimal, an exponent, `NaN` or an infinity |

The header block carries `BACKEND`, `VANTAGE`, `NAME`, `HOST` (only when the
query was run for one host) and `EVALUATED_AT`. Every result is answered by
the backend and vantage the config named; Vigil never fails over silently —
if the configured backend cannot be reached the command exits 4 and says so.

## vigil grafana health

Calls `GET /api/health` on the named grafana backend with a 2s timeout, a
16 KiB body cap and no redirects. Healthy means a 200 whose body reports the
database ok; a login page or any other non-health body is `not_health`, and
a non-200 is `http_status`.

The document is printed only when the backend is healthy: an unhealthy check
is exit 4 with one error line on stderr and empty stdout. Grafana is a
source, never an authority — when it is down, nothing else moves: not
`overall`, not the chip, not any other command.

Output (a key-value block; the `DETAIL_CODE` line appears only when the
document carries the field):

```
BACKEND     grafana
STATE       ok
CHECKED_AT  2026-11-14T09:00:00Z
```

## vigil sources

Lists one row per configured backend with its reachability. Table columns,
in order:

| Column | Content |
| --- | --- |
| `ID` | the backend id from the config |
| `KIND` | `prom` or `grafana` |
| `STATE` | `ok`, `stale` or `unavailable` |
| `OBSERVED_AT` | when the backend was last checked; `-` when never |
| `LAST_OK` | the last time the check succeeded; `-` when it never has |
| `DETAIL_CODE` | why a row is down; the column exists only when some row carries one |
| `VANTAGE` | the prom vantage that answered; the column exists only when some row carries one |

A prom row is checked through `/-/ready` and carries its vantage; a grafana
row uses the health check. Rows are data: a down backend is a row state, and
the command still exits 0. `last_ok` stays null — no state is kept between
runs.

This command lists backends only, and stays that way: the summary's
`sources[]` already is the per-source view, with one row for each authority,
for Scry and for each Cubit host. Use `vigil summary` (or `GET /v0/sources`
on a listener) to see them.

## vigil summary

Reads the documents the mesh published at their `path_ref` — Simplex's probe,
Augur's verdict and Scry's status — and prints one `vigil.summary/v0`. It
reads files only: no backend is contacted, no program is run and nothing
listens.

```
vigil summary --config FILE [--overlay FILE] [--json] [--now TIME]
```

`vigil simplex summary` is the command's earlier name. It is not listed in the
help, it is kept through `v0.x`, and it gives byte-identical stdout, stderr and
exit codes. New scripts use `vigil summary`.

| Flag | Meaning |
| --- | --- |
| `--config PATH` | required; it must declare a `simplex` authority, or the command exits 3 (`missing_authority`) |
| `--overlay PATH` | optional; checked against the config when given, and never used to contact anything |
| `--json` | the document alone, one line |
| `--now <RFC 3339>` | pin the clock; `generated_at`, every age and freshness come from it |

What it evaluates:

- Every configured authority appears in `verdicts[]` and `sources[]`, in
  config order. Simplex and Augur are read from their `path_ref`; an
  authority that is absent, unreadable, undecodable or on an unknown major
  is reported `unavailable` (`source_unavailable` or `schema_major`) and
  `overall` is at least YELLOW. A `via: push` authority is read only while
  `serve` runs, so a one-shot run reports it `unavailable`. Backends add no
  rows. A configured `sources[]` entry with id `scry` adds one row of that
  kind and the `scry{}` block, and never a verdict. A pushed `cubit` source
  adds one row for each configured host and the `cubit{}` block; a one-shot
  run has no testimony, so each host reads `unavailable`. A pushed Simplex
  authority with `authorities[].vantages[]` adds one `sources[]` row per
  configured vantage carrying `vantage`, judges each vantage independently
  with its own `received_at` and freshness, and reports each configured
  vantage `unavailable` in a one-shot run. When at least two vantages are
  fresh it adds the optional `matrix{}` block, reduced by Simplex's
  `simplex.matrix/v0` (`matrix.Host`, `matrix.Fabric` and closed finding
  kinds `partition`, `quorum_short`, `fabric_split`, `self_partitioned`);
  single-vantage summaries omit it. `matrix{}` and
  `self_partitioned` are data only and never change `overall`, a verdict's
  severity or the exit code.
- Augur's `augur{}` block is the projection of its verdict: the count
  partition over every alert, the raising alerts (RED first, then oldest,
  then host and name, at most 50) and `omitted`. It is data only: it never
  changes `overall`, the exit code or `hosts[]`, which stays Simplex's.
- The document is fresh within the authority's `stale_after` (else
  `freshness.stale_after`) and its own `valid_for`; `freshness.skew_budget`
  bounds the clock difference. `received_at` is the file's modification time,
  never later than now.
- A Scry source follows the same rules. Its row reads `ok` while the file is
  current, `stale` with `source_stale` past `eff_valid_for` or `clock_skew`
  when it leads the clock, and `unavailable` when the file is missing or
  refused or when a current document observed nothing. Whatever it says,
  `overall`, `verdicts[]`, `hosts[]` and the exit code do not move.
- Declaration drift compares the document with the config's `declaration`. A
  one-shot run keeps no record of when that changed, so there is no grace
  window: `in_grace` is false and `declaration_grace_s` has no effect here.

Exit codes:

| Code | Meaning |
| --- | --- |
| 0 | `overall` GREEN |
| 1 | `overall` YELLOW; a stale or drifted document, or an unavailable authority beside a readable one, is at least this |
| 2 | `overall` RED, a blind vantage included |
| 3 | usage or configuration error |
| 4 | `overall` null: no authority could be read; the summary is still printed |
| 5 | a wildcard `listen` in the config, or a token file shared between routes |
| 6 | internal error, or the output could not be written |

With 0, 1, 2 and 4 the document is on stdout and stderr is empty. Otherwise
there is no document, only the error line. An interrupted run also exits 4,
with the error code `interrupted` and no document.

When the document is unusable, its `sources[]` row says why in `detail_code`:
`source_unavailable` or `schema_major`. The path and the underlying error are
never printed.

The table has a header block (`OVERALL`, which reads `unavailable` when null,
`GENERATED_AT`, `VANTAGE`, `VANTAGE_STATUS`, `DECLARATION`), then verdicts,
hosts, sources and the declaration comparison. A verdict row shows its age.
When Simplex is stale, every host row says so and shows the age too. The
sources table shows a `VANTAGE` column when some row carries a vantage (such
as the per-vantage rows of a multi-vantage Simplex authority), and the
`matrix{}` block is data only and never printed in the table.

## vigil gate

Decides whether the subjects a caller needs are fit and fresh, and prints one
`vigil.gate/v0`. The answer is built from one `vigil.summary/v0` and nothing
else: the gate never edits the summary, never probes a backend and never runs a
program.

```
vigil gate --needs SPEC [--needs SPEC] [--max-severity green|yellow]
           [--require-fresh=false] [--json] SOURCE
```

A subject is `kind:name`, and a `--needs` value may hold several separated by
commas, so `--needs host:core,source:scry` and two `--needs` flags are the same
request. A subject named twice is answered once, in the order it was named
first, and at most 64 subjects are accepted.

| Kind | Name | Answered from |
| --- | --- | --- |
| `host:<slug>` | a Simplex host slug | `hosts[]`, and the Simplex authority's freshness |
| `cluster:<alias>` | a Scry cluster alias, which may start with a digit | the `scry{}` block and its source row |
| `authority:<id>` | a configured authority id | its `verdicts[]` entry and its source row |
| `source:<id>` | any source id, `cubit` included | every source row of that id |

| Flag | Meaning |
| --- | --- |
| `--needs SPEC` | required; one or more subjects, repeatable and comma-separated |
| `--max-severity green\|yellow` | the worst colour a subject may carry (default `green`); `RED` and a null colour never pass |
| `--require-fresh` | `true` by default: a stale source fails its subject; `--require-fresh=false` reads a stale source as current-but-stale and passes it |
| `--json` | the document alone, one line |

Exactly one source feeds the gate; none, or more than one, exits 3:

| Source | Flags | What is read |
| --- | --- | --- |
| a live Vigil | `--url-file FILE --token-file FILE` | one `GET /v0/summary` through `internal/httpx` |
| the config | `--config FILE [--overlay FILE]` | the same reader `vigil summary` uses, so the two cannot disagree |
| a saved document | `--from-summary FILE` | one `vigil.summary/v0` file, read strictly |

Neither the URL nor the token is ever an argument or an environment value, and
neither is printed: not in the document, not in an error, not in a log line. The
URL file must be a regular file, not a symlink, at most 4 KiB, and hold an
`http` or `https` base URL. The token file is read by the server's own loader
and follows the rules under [vigil serve](#vigil-serve): a regular file, not a
symlink, mode `0600` or tighter, owned by the user, at most 4 KiB, holding a
secret of at least 32 bytes. A saved summary is opened once without following a
symlink and without blocking, so a symlink, a directory, a named pipe and a file
over 4 MiB are refused, and the body must be exactly one `vigil.summary/v0`
document: a repeated member name, a member the schema does not name and another
`apiVersion` are refused.

Exit codes:

| Code | Meaning |
| --- | --- |
| 0 | every required subject passed; the document is on stdout |
| 2 | the gate failed; the `vigil.gate/v0` document is still on stdout |
| 3 | usage: no subject, an invalid subject, a bad `--max-severity`, no source or more than one, or a config the loader refuses |
| 4 | Vigil was unreachable, an answer was not a summary, the URL file was unusable, or `--from-summary` was unreadable or not the contract |
| 5 | the read token was missing, unusable or not accepted (HTTP 401 or 403) |
| 6 | internal error, or the output could not be written |

A clause says `state` (`ok`, `missing`, `stale`, `unavailable` or `unobserved`),
the subject's own `severity` where the summary publishes one, whether it is
`fresh`, whether it `pass`es, and the `reasons` behind it. A subject the summary
does not name is `missing` with `subject_missing`. `pass` is true only when at
least one subject was asked about and every clause passes.

```json
{"apiVersion":"vigil.gate/v0","generated_at":"2026-12-13T20:00:00Z","pass":true,"overall":"GREEN","max_severity":"green","clauses":[{"subject":"host:core","state":"ok","severity":"GREEN","fresh":true,"pass":true,"reasons":[]}]}
```

The table has the same header (`PASS`, `OVERALL`, `MAX_SEVERITY`,
`GENERATED_AT`) and one row per clause (`SUBJECT`, `STATE`, `SEVERITY`, `FRESH`,
`PASS`, `REASONS`), and is printed on the same exit codes.

## vigil validate

Validates a `vigil.config/v0` file (`--config`) and an optional
`vigil.overlay/v0` file (`--overlay`) using the strict loader without
contacting any backend. Config validation admits optional top-level
`declaration` (`^sha256:[0-9a-f]{64}$` or `null`).

Exits `0` when valid (`ok` in human output, or one `vigil.validate/v0` line
with `--json`:
`{"apiVersion":"vigil.validate/v0","status":"ok","config":true,"overlay":<bool>}`),
`3` on a missing `--config` or on config or overlay errors, and `5` on a
wildcard `listen` address.

## vigil serve

```
vigil serve --config FILE [--overlay FILE] [--allow-nonloopback] [--now TIME]
```

| Flag | Meaning |
| --- | --- |
| `--config PATH` | required; supplies `listen`, authorities, freshness and token locators |
| `--overlay PATH` | optional; checked against the config when given, and never used to dial a backend |
| `--allow-nonloopback` | permit a `listen` address that is not loopback |
| `--now <RFC 3339>` | pin the clock for every summary the listener returns |

Starts the HTTP listener on the configured `listen` address (default
`127.0.0.1:10082`). A missing token file, one the token rules refuse (below),
an empty token, one secret used for two routes, a wildcard
`listen`, a non-loopback `listen` without `--allow-nonloopback`, or a bind
failure (`bind_failed`) exits **5** before any route opens, with one
`vigil.error/v0` line on stderr and nothing on stdout. One secret may not open two doors: the read, the
signal and the testimony tokens must each be a different file, and a shared one
is `token_shared`. Each Cubit host's token and each pushed Simplex vantage
token must also differ from every other host or vantage token and from those
three, and each pushed Cubit host slug is at most 26 characters (a drift
witness is `cubit-` plus the host). A pushed Simplex authority's
`authorities[].vantages[]` configures 1 to 16 `{slug, token_file}` entries
(`slug` matches `^[a-z][a-z0-9-]{0,31}$`); duplicate slugs are exit 3, a
missing or unusable vantage token is exit 5 (`missing_vantage_token`,
`vantage_token_unusable`), and a shared one is `token_shared`.

A token file must be a regular file, not a symlink, mode `0600` or tighter,
owned by the user Vigil runs as, at most 4 KiB and holding a secret of at least
32 bytes. It is opened once
and read from that descriptor. The refusal of a file that exists names its path
and the reason, never its content.

Routes on `vigil serve`:

| Route | Method | Auth |
| --- | --- | --- |
| `/healthz` | GET | open; returns `{"status":"ok"}` only |
| `/v0/summary` | GET | read token (`Authorization: Bearer`) |
| `/v0/hosts`, `/v0/hosts/{id}` | GET | read token |
| `/v0/sources` | GET | read token (the authority rows of `vigil.summary/v0`, not a live backend probe) |
| `/v0/history` | GET | read token (`?limit=N` takes the newest N changes; 1 to 256) |
| `/v0/signals` | GET, POST | read token for GET; signal token for POST |
| `/v0/testimony/{source}` | POST | the testimony token for a pushed authority (`simplex`, `augur`), or for a Simplex authority with `vantages[]` that vantage's own token (strictly from the token, never the path); the host's own token for a pushed `cubit` source |

`GET /v0/summary` returns the same bytes as `vigil summary --json` for
the same config, overlay check, and clock. `GET /v0/hosts` returns the
`hosts[]` slice from that summary; `GET /v0/hosts/{id}` returns one host or
404; `GET /v0/sources` returns the summary `sources[]` slice only.

`GET /v0/history` returns `vigil.history/v0`: the colour changes the listener
saw while serving, newest first, in an in-memory ring of 256 events. One event
is recorded each time `overall` or a verdict source changes colour, and the
first observation of a subject records `from: null`. A colour that did not
change adds no event, and reading the history is not itself an observation.
`?limit=N` takes the newest N; a value above 256 is clamped to the ring's
capacity, and a value that is not a positive integer is `400 bad_request`. The
ring never outlives the process.

```json
{"apiVersion":"vigil.history/v0","generated_at":"2026-12-13T20:00:00Z","events":[{"observed_at":"2026-12-13T20:00:00Z","generated_at":"2026-12-13T20:00:00Z","subject":"overall","from":"GREEN","to":"YELLOW","reasons":["source_stale"]}]}
```

`GET /v0/signals` returns the live in-memory signals (read token).
`POST /v0/signals` accepts a `vigil.signal/v0` body up to 4 KiB (signal token
only; the read token on POST yields the same 401 as a missing credential).
`POST /v0/testimony/{source}` accepts a witness document up to 4 MiB with the
testimony token when the authority is configured `via: push` (`simplex` or
`augur`), that Simplex vantage's own token when the authority configures
`vantages[]` (`403` `vantage_mismatch` if the document names another
vantage, and the generic testimony token does not open the per-vantage
route), or that Cubit host's own token when `cubit` is pushed (`403`
`host_mismatch` if the document names another host); success is **202** with
`vigil.receipt/v0`. Each value is stored at `simplex/<vantage>` with its own
`received_at` and projection taken at accept, and each `/v0/testimony/simplex`
push is judged against its own freshness. The testimony route authenticates
before it looks at `{source}`: a caller with no push token gets the same 401
for every name, and only a push-token holder is told `unknown_source`. The
read token is required on every other `/v0/*` route on any bind. Missing and
wrong credentials get byte-identical 401 bodies with no `WWW-Authenticate`
header:

```json
{"apiVersion":"vigil.error/v0","error":{"code":"unauthorized"}}
```

Every other non-200 is a `vigil.error/v0` document (`not_found`,
`method_not_allowed`, `bad_request`, `body_cap`, `invalid_signal`, `rate_limited`,
`unknown_source`, `stale_testimony`, `schema_major`, `source_unavailable`,
`clock_skew`, `vantage_mismatch`, `host_mismatch`, `internal`). A testimony body dated later than the server clock
plus `freshness.skew_budget` is **400** `clock_skew` and is not stored. Unknown paths are 404; the wrong method on a known path is 405.
JSON only. A recovered panic is a 500 `internal` and one line on stderr naming
the route and the panic's type, never its value.

SIGINT and SIGTERM stop the listener gracefully; the command exits **0**.
`bind_failed` means only that the listener could not open. Any other error that
ends `serve` is `serve_failed`, also exit **5**: for example a request still in
flight when the five-second shutdown deadline passes.

A wildcard `listen` is rejected in every spelling. A non-loopback bind needs
`--allow-nonloopback` and one explicit address in the config. Quote a
bracketed IPv6 value in YAML: `listen: "[::1]:10082"`.

Signal and testimony limits are stated in [docs/semantics.md](semantics.md).

## Configuration

Commands read `vigil.config/v0` (strict: unknown keys are errors). See
`example.config.yaml` for a valid starting point — it shows the optional
`vantage` label on the prom backend — and `example.overlay.yaml` for where
addresses and the `hosts[]` instance mapping live. An overlay is never
committed; the tracked example uses only documentation placeholders. Token
files are referenced by environment variable or path, never a value.
