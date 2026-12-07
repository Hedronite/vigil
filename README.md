# Vigil

Vigil is one small Go binary that answers "is the mesh healthy, and who says
so?" in one document, `vigil.summary/v0`. It reads what other tools have
already published, combines their verdicts, and shows it on the command line or
over a loopback HTTP listener, to a person, an agent or Facet.

**What Vigil is**

- A combiner of verdicts. Simplex and Augur each publish their own; Vigil takes
  the worst of them and keeps who said what.
- A reader of data. Scry's cluster status and each host's Cubit disk scan ride
  along as information that colours nothing.
- A query surface over **named** Prometheus and Grafana backends.

**What Vigil is not**

- Not a prober: it never dials a host.
- Not a rules engine: it computes no severity from raw data.
- Not a query proxy: no command or route takes a URL, a selector or PromQL.
- Not a dashboard: it has no web UI.
- Not a runner: it never executes another program and holds no cluster
  credentials.

`oculi`, a read-only terminal view of a running `vigil serve`, is in the same
repository: see [docs/oculi.md](docs/oculi.md).

## The shape

```
 AUTHORITIES (colour overall)
 Simplex ── probe document ── file or push ──▶┌───────┐
 Augur   ── verdict ───────── file or push ──▶│       │── vigil.summary/v0 ──▶ you, an agent, Facet
                                              │ Vigil │   CLI, or GET with the read token
 DATA (never colours)                         │       │
 Scry    ── status document ─ file ──────────▶│       │◀── vigil.signal/v0 ─── POST, signal token
 Cubit   ── scan document ─── push per host ─▶└───────┘
                                                  │
                      named queries ──▶ Prometheus, Grafana
```

## Install

Releases begin at `v0.1.0`. Each release on the
[releases page](https://github.com/Hedronite/vigil/releases) has an archive for
`linux/amd64`, `linux/arm64` and `darwin/arm64`, a `SHA256SUMS` file and a
build provenance attestation for each archive.

```console
$ VERSION=0.1.0 OS=linux ARCH=amd64        # or: linux arm64, darwin arm64
$ BASE=https://github.com/Hedronite/vigil/releases/download/v$VERSION
$ curl -fsSLO $BASE/vigil_${VERSION}_${OS}_${ARCH}.tar.gz
$ curl -fsSLO $BASE/SHA256SUMS

# 1. the checksum
$ grep " vigil_${VERSION}_${OS}_${ARCH}.tar.gz\$" SHA256SUMS | sha256sum -c -       # Linux
$ grep " vigil_${VERSION}_${OS}_${ARCH}.tar.gz\$" SHA256SUMS | shasum -a 256 -c -   # macOS
#    or check every file you downloaded. SHA256SUMS also lists the bare binaries,
#    which are not published, so say to skip what is not there:
$ sha256sum -c --ignore-missing SHA256SUMS                                           # Linux
$ shasum -a 256 -c --ignore-missing SHA256SUMS                                       # macOS

# 2. the build provenance (needs the GitHub CLI): proves this repository's
#    release workflow built the archive. Off a terminal it prints nothing, so
#    read the exit code.
$ gh attestation verify vigil_${VERSION}_${OS}_${ARCH}.tar.gz --repo Hedronite/vigil; echo $?

$ tar xzf vigil_${VERSION}_${OS}_${ARCH}.tar.gz
$ ./vigil_${VERSION}_${OS}_${ARCH}/vigil version
vigil v0.1.0 (commit 1a2b3c4d5e6f, go1.27.4)
```

The archive holds `vigil`, `LICENSE` and `README.md`. Vigil is a static binary
with no runtime dependencies.

From `v0.1.1`, each release also carries `oculi`, the read-only terminal view,
as `oculi_<version>_<os>_<arch>.tar.gz`, checked the same way. See
[docs/oculi.md](docs/oculi.md).

To build from source instead, with the Go release `go.mod` names:

```console
$ git clone https://github.com/Hedronite/vigil && cd vigil
$ CGO_ENABLED=0 go build -trimpath ./cmd/vigil
$ ./vigil version
```

## Quickstart

One authority from a file. Save this as `config.yaml`:

```yaml
apiVersion: vigil.config/v0
authorities:
  - id: simplex
    path_ref: env:VIGIL_SIMPLEX_DOC
tokens:
  read_file: env:VIGIL_READ_TOKEN_FILE
  signal_file: env:VIGIL_SIGNAL_TOKEN_FILE
```

Point it at the document Simplex writes
(`simplex check --config simplex.yaml --json --out probe.json`) and ask:

```console
$ export VIGIL_SIMPLEX_DOC=$PWD/probe.json
$ vigil validate --config config.yaml
ok
$ vigil summary --config config.yaml          # a table; the exit code is the verdict
$ vigil summary --config config.yaml --json   # the document alone
```

To serve it on loopback, make the two tokens the listener needs. A token file
holds one secret of at least 32 bytes, is readable by its owner only, and is
never named on a command line by its content:

```console
$ mkdir -m 0700 tokens
$ (umask 077; openssl rand -hex 32 | tr -d '\n' > tokens/read)
$ (umask 077; openssl rand -hex 32 | tr -d '\n' > tokens/signal)
$ export VIGIL_READ_TOKEN_FILE=$PWD/tokens/read VIGIL_SIGNAL_TOKEN_FILE=$PWD/tokens/signal
$ vigil serve --config config.yaml &
$ curl -s -H @<(printf 'Authorization: Bearer %s' "$(cat tokens/read)") http://127.0.0.1:10082/v0/summary
```

The `-H @file` form keeps the token out of the process list. For a service
manager, see [docs/deploy.md](docs/deploy.md).

## Commands

| Command | What it does |
| --- | --- |
| `vigil summary` | one `vigil.summary/v0` from the published documents; the exit code is the verdict |
| `vigil serve` | the summary and its parts over HTTP, plus signals and testimony push |
| `vigil validate` | check a config and an optional overlay without contacting anything |
| `vigil sources` | one row per configured **backend** with its reachability |
| `vigil prom targets` | scrape targets of the named Prometheus backend |
| `vigil prom query <name>` | run a named query from the config |
| `vigil grafana health` | health of the named Grafana backend |
| `vigil version` | version, commit, Go runtime |

`vigil simplex summary` still works and answers exactly as `vigil summary`
does; it is kept through `v0.x`.

Every command takes `--config`, `--overlay`, `--json` and `--now`. Details are
in [docs/cli.md](docs/cli.md).

## Exit codes

Codes 0 to 2 are verdicts: the document was built and its severity is the code.
No error ever exits 0, 1 or 2.

| Code | Meaning |
| --- | --- |
| 0 | `summary`: GREEN. Other commands: success |
| 1 | `summary`: YELLOW (a stale or missing authority is at least this) |
| 2 | `summary`: RED |
| 3 | usage or configuration error |
| 4 | `summary`: no authority could be read (the document is still printed). Others: backend unreachable |
| 5 | startup: a token file, the listen address or the bind; or a shutdown that outlived its deadline |
| 6 | internal error, or the output could not be written |

## Reasons and codes

Authorities own their reason strings and Vigil passes them through. Vigil's own
reasons on a verdict, and detail codes on a source row:

| Code | Meaning |
| --- | --- |
| `source_stale` | the document is older than it may be |
| `source_unavailable` | no usable document: missing, unreadable, refused or never pushed |
| `schema_major` | the document is on a major version this build does not read |
| `clock_skew` | the document's clock and Vigil's differ beyond the skew budget |
| `authority_unavailable` | a configured authority could not be read; `overall` is at least YELLOW |
| `declaration_drift` | an authority runs another watch declaration past the grace window |

A failed command prints one `vigil.error/v0` line on stderr and nothing on
stdout. A refused request to the listener gets the same document:

| Code | HTTP | Meaning |
| --- | --- | --- |
| `unauthorized` | 401 | no valid token for this route; the same bytes for every cause |
| `host_mismatch` | 403 | a Cubit token pushed another host's document |
| `unknown_source` | 404 | a push-token holder named a source that takes no push |
| `not_found` | 404 | no such path or host |
| `method_not_allowed` | 405 | wrong method |
| `stale_testimony` | 409 | the store already holds a newer document |
| `body_cap` | 413 | the body is over the cap (4 MiB for testimony, 4 KiB for a signal) |
| `invalid_signal`, `schema_major`, `source_unavailable`, `clock_skew` | 400 | the body was refused |
| `rate_limited` | 429 | too many signals from one address |
| `internal` | 500 | a fault in Vigil |

At startup, exit 5 names what is wrong: `missing_read_token`,
`missing_signal_token`, `missing_testimony_token`, `missing_cubit_token`,
`token_unusable`, `cubit_token_unusable`, `token_shared`, `wildcard_listen`,
`non_loopback_listen` or `bind_failed`.

## Reading a summary

- `overall` is the worst severity among the readable verdicts, after three
  caps: a stale verdict counts as at least YELLOW; while a configured authority
  is unavailable it is at least YELLOW; while an authority has drifted past the
  grace window it is at least YELLOW. With no readable authority it is null,
  and null is never GREEN.
- `verdicts[]` says which authority said what: its `state`, the severity as
  published, its reasons and `observed_at`.
- `vantage` and `hosts[]` come from Simplex only.
- `sources[]` is where status lives: one row per authority, Scry source and
  Cubit host.
- `augur{}`, `scry{}` and `cubit{}` are data.

A stale answer is shown with its age and never as current. Unavailable is shown
as unavailable. Neither ever shows the last GREEN.

### What never colours

These change neither `overall`, `verdicts[]`, `hosts[]` nor the exit code,
whatever they say:

- Scry's status, including a RED cluster.
- Cubit's disk data. It carries no severity at all.
- The `augur{}` block. Augur's verdict counts once, in `verdicts[]`.
- Grafana and Prometheus health.
- Signals, however many arrive.

## Testimony push and token files

A producer on another host can post its document to a running listener instead
of writing a file Vigil reads. Configure the authority or source with
`via: push`.

| Producer | Route | Token |
| --- | --- | --- |
| Simplex, Augur | `POST /v0/testimony/simplex`, `/v0/testimony/augur` | the testimony token (`tokens.testimony_file`) |
| Cubit | `POST /v0/testimony/cubit` | that host's own token (`sources[].hosts[].token_file`) |
| Scry | none; read from a file | none |

Every token is a different secret: read, signal, testimony and one for each
Cubit host. A listener refuses to start when two are the same. A token file must
be a regular file (not a symlink), mode `0600` or tighter, owned by the user
that reads it, at most 4 KiB and holding a secret of at least 32 bytes. The route checks the token before it looks at
the source name, so a caller without one learns nothing about what is
configured. Testimony is kept in memory: after a restart each source reads
`unavailable` until it pushes again.

## Configuration

`example.config.yaml` is a valid starting point. Slugs only; tokens and
documents are named by environment variable or absolute path. Backend addresses
live in a separate overlay (`example.overlay.yaml` shows the shape; a real one
is never committed). Both are strict: an unknown key is an error.

## Security

- The default bind is `127.0.0.1:10082`. Wildcard binds are refused in every
  spelling. A non-loopback bind needs `--allow-nonloopback` and one explicit
  address.
- Every `/v0/*` route needs a token on every bind. Transport is plain HTTP:
  expose it only on a network that encrypts the link. Vigil adds no TLS.
- Secrets come from files, never from arguments. Output carries host slugs:
  no addresses and no paths.

Report a vulnerability privately: [SECURITY.md](SECURITY.md).

## Documents

Schemas are under [`schema/`](schema): `vigil.summary`, `vigil.signal`,
`vigil.receipt`, `vigil.error`, `vigil.config`, `vigil.overlay`,
`vigil.sources`, `vigil.targets`, `vigil.query`, `vigil.health` and
`vigil.validate`, each at `v0`. Within `v0` a document changes only by
addition; a reader refuses a major version it does not know.

## Further reading

- [docs/cli.md](docs/cli.md): every command and table
- [docs/semantics.md](docs/semantics.md): what each field means and the verdict rules
- [docs/deploy.md](docs/deploy.md): running it as a service
- [docs/performance.md](docs/performance.md): measurements and budgets
- [CONTRIBUTING.md](CONTRIBUTING.md)

## License

Apache-2.0.
