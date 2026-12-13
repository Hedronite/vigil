# watch/ — one declaration, five witness configs

A **watch** is the whole synthetic world the five binaries are configured
against: which hosts exist, which clusters to expect light or dark, Cubit's
roots, volumes and memory collector, the Prometheus, Alertmanager, Grafana and
Vigil endpoints, Augur's holds, and how fresh each source may be. It is written
once in Nickel, checked by contracts before anything is exported, and emitted as
one valid config per binary.

| File | What it is |
| --- | --- |
| `law.ncl` | The shared vocabulary and the one `Watch` contract (N1, N2, N3). |
| `emit.nu` | Emits the five configs and `manifest.json` from a world. |
| `examples/world.ncl` | One complete synthetic watch, on reserved `.invalid` names. |
| `tests/` | Negative fixtures, one rule each, and the suite that runs them. |

Requirements: `nickel 1.17.0` and `nu 0.116.1`. Nothing here is compiled and
nothing here runs a Go binary; the five witness binaries are separate tools.

## Emit

```sh
nu watch/emit.nu watch/examples/world.ncl --out /var/tmp/vigil-watch/out
```

`emit.nu` runs `nickel export --format json <world>` **once**, before it creates
`--out` or writes a byte. A world that breaks a contract therefore exits
non-zero with the contract's message and leaves the filesystem alone. On
success it writes six files:

| File | Document |
| --- | --- |
| `simplex.yaml` | `simplex.config/v0` |
| `augur-policy.yaml` | `augur.policy/v0` |
| `scry.toml` | `scry.config/v0` (TOML has no null, so no empty key is emitted) |
| `cubit.yaml` | `cubit.config/v0` |
| `vigil.yaml` | `vigil.config/v0` |
| `manifest.json` | `vigil.watch-manifest/v0` |

Every config carries the same `declaration`, computed once from the world:

```
watch_hash  = sha256(compact canonical JSON of the exported watch)
declaration = "sha256:" + watch_hash
```

*Canonical* means every object's keys sorted by name, recursively, in the
compact form `to json --raw` produces. Two runs over the same world are
byte-identical across all six files, and `manifest.json` lists each config's
SHA-256 over the bytes written:

```json
{
  "apiVersion": "vigil.watch-manifest/v0",
  "watch_hash": "<64 hex>",
  "declaration": "sha256:<64 hex>",
  "files": [
    { "path": "augur-policy.yaml", "sha256": "<64 hex>" }
  ]
}
```

## What the contracts refuse

`law.ncl` is closed: an unknown field is an error, so a typo cannot silently
drop a host, a hold or a root. Three families of rule run at export time.

- **N1, whole numbers.** Every duration, count, port and threshold is an
  integer: `PosInt` and `NonNegInt` refuse a fraction. Nickel has one number
  type, so a literal such as `2.0` normalises to `2`; `2.5` is refused.
- **N2, shared vocabulary.** `Slug`, `HostSlug26`, `ClusterAlias`, `Severity`,
  `Reason` and `Timestamp` are anchored regexes taken from the five contracts.
  A Cubit push host is at most 26 characters (`^[a-z][a-z0-9-]{0,25}$`); port
  18080 is refused everywhere Simplex could dial it; an Augur default is
  `YELLOW` or `RED`, never `GREEN`; a Vigil `path_ref` and `token_file` is
  `env:NAME` or an absolute path; a hold expiry is RFC 3339 **UTC**, so the
  offset form is refused.
- **N3, cross-tool invariants.** Every check names all of its violations at
  once:
  - **(a)** `freshness.<source>.stale_after_s >= 2 * interval_s`, and Vigil's
    global bound covers every source.
  - **(b)** Every host named by Simplex, Augur (`first_class_hosts`, rules,
    holds) or Cubit (`cubit.host`, Vigil's cubit push hosts) exists in
    `hosts[]`.
  - **(c)** Every Vigil authority and source `path_ref` equals the `out` path of
    the producer that writes it (`producers[]`), and a Simplex canary has a
    `ts_reach` check answering on the same host and port.
  - **(d)** An `announced_dark` hold carries an RFC 3339 UTC `expires_at`, and
    the other two kinds carry none, as `augur.policy/v0` requires.
  - **(e)** The Cubit push host slug is at most 26 characters.

## Check it

```sh
nu watch/tests/run.nu
```

The suite runs the seven negative fixtures under `tests/`, each of which breaks
exactly one rule, and asserts three things per fixture: `nickel export` fails
with that rule's message; `emit.nu` exits non-zero; and no file appears in a
fresh `--out`, nor in one that already existed. It then emits the example world
twice into two directories, compares all six files byte for byte, recomputes the
canonical watch with its own key sort, and checks `manifest.json`'s `watch_hash`,
`declaration` and per-file digests against the bytes on disk.

## Validate against the five real binaries

`watch/examples/world.ncl` names Cubit roots and volumes under
`/var/tmp/vigil-watch`, a throwaway rig. `cubit validate` stats a volume, so
those directories must exist on the host that runs the witness; nothing else is
created. The three producer output paths are declared but not written, because a
validator must not need a live producer.

```sh
RIG=/var/tmp/vigil-watch
mkdir -p "$RIG"/{kube,out} \
         "$RIG"/roots/{checkout,build-target,cargo-cache} \
         "$RIG"/volumes/{work,scratch}

nu watch/emit.nu watch/examples/world.ncl --out "$RIG/out"
cd "$RIG/out"

simplex validate --config simplex.yaml
augur  validate --policy augur-policy.yaml
scry   validate --config scry.toml
cubit  validate --config cubit.yaml
vigil  validate --config vigil.yaml
```

All five exit `0` on the emitted files. Two notes on what the validators report:

- `simplex validate` prints one warning, `no overlay found: addresses not
  checked`, when no `simplex.overlay.yaml` is reachable: addresses are slugs
  here and the overlay is a private, untracked file. Warnings do not change the
  exit code.
- `scry validate` opens no kubeconfig and contacts no cluster, so the declared
  `kubeconfig` paths do not have to exist.

`vigil.yaml` names backend **ids** only. Addresses live in `vigil.overlay/v0`,
which is keyed by those ids and is never committed; `example.overlay.yaml` at
the repository root shows the shape. No `*.overlay.yaml` may be tracked, and
`scripts/scrub.sh` fails the build if one is.

## Adding a host or a hold

Add it to the world, not to the emitted files: the emitted files are products.
A new host is one entry in `hosts[]`; a new announced dark is one entry in
`holds[]` with an `expires_at`; a new Vigil witness is one entry in
`producers[]` plus the `path_ref` that names it. The contracts then decide
whether the rest of the watch still lines up.
