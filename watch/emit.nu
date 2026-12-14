#!/usr/bin/env nu
# watch/emit.nu — turn one watched world into the five witness configs.
#
#   nu watch/emit.nu watch/examples/world.ncl --out DIR
#
# The world is a Nickel file checked by `watch/law.ncl`. This script runs
# `nickel export --format json` first and stops on any failure, so an N1, N2 or
# N3 violation exits non-zero before the output directory is created or a byte
# is written.
#
# On success it writes six files into DIR:
#
#   simplex.yaml        simplex.config/v0
#   augur-policy.yaml   augur.policy/v0
#   scry.toml           scry.config/v0 (TOML has no null: no empty keys)
#   cubit.yaml          cubit.config/v0
#   vigil.yaml          vigil.config/v0
#   manifest.json       vigil.watch-manifest/v0
#
# Every config carries the same `declaration`, computed once here:
#
#   watch_hash  = sha256(compact canonical JSON of the exported world)
#   declaration = "sha256:" + watch_hash
#
# "Canonical" means every object's keys sorted by name, recursively, and the
# compact form (no spaces, no newlines) that `to json --raw` produces. Two
# runs over the same world are byte-identical, including manifest.json, and
# manifest.json's `files[]` hashes are the hashes of the bytes written.

# canon: sort every object key recursively, so the serialised form depends on
# the data alone and never on the order a document happened to be written in.
def canon [v] {
  let t = ($v | describe)
  if ($t | str starts-with 'record') {
    if (($v | columns) | is-empty) { return {} }
    $v
    | transpose key value
    | each {|row| {key: $row.key, value: (canon $row.value)} }
    | sort-by key
    | reduce --fold {} {|row, acc| $acc | insert $row.key $row.value }
  } else if ($t | str starts-with 'list') or ($t | str starts-with 'table') {
    $v | each {|item| canon $item }
  } else {
    $v
  }
}

# yaml_text: canonical YAML with exactly one trailing newline.
def yaml_text [] {
  ((canon $in | to yaml) | str trim -r) + "\n"
}

# seconds: a whole number of seconds as the Go-style duration every config uses.
def seconds [n] { $"($n)s" }

# optional: the value at a key, or null when the key is absent.
def optional [rec: record, key: string] { $rec | get --optional $key }

def main [
  world: path      # the world to emit: a Nickel file checked by watch/law.ncl
  --out: path      # directory the six files are written into
] {
  if $out == null {
    error make {msg: "--out DIR is required"}
  }

  # One export, before anything is created. A contract violation stops here.
  let run = (^nickel export --format json $world | complete)
  if $run.exit_code != 0 {
    print -e ($run.stderr | str trim)
    error make {msg: $"nickel export failed for ($world): nothing was written"}
  }

  let watch = ($run.stdout | from json)
  let canonical = (canon $watch | to json --raw)
  let watch_hash = ($canonical | hash sha256)
  let declaration = $"sha256:($watch_hash)"

  # simplex.config/v0. Ports are explicit only where the world names one.
  let simplex = ({
    apiVersion: "simplex.config/v0"
    declaration: $declaration
    vantage: {
      id: $watch.simplex.vantage.id
      canaries: ($watch.simplex.vantage.canaries | each {|c|
        {host: $c.host, kind: "ts_reach", target: $":($c.port)"}
      })
    }
    hosts: ($watch.simplex.hosts | each {|h|
      {
        id: $h.slug
        checks: ($h.checks | each {|c|
          let base = {kind: $c.kind, expected: $c.expected}
          let port = (optional $c "port")
          let with_port = if $port == null { $base } else { $base | insert port $port }
          let path = (optional $c "path")
          if $path == null { $with_port } else { $with_port | insert path $path }
        })
      }
    })
  } | yaml_text)

  # augur.policy/v0. A rule may name one host and may escalate after a hold.
  let augur = ({
    schema: "augur.policy/v0"
    declaration: $declaration
    default: $watch.augur.default
    host_label: "host"
    replica_label: "replica"
    watchdog: {
      alertname: $watch.augur.watchdog.alertname
      deadman_window: (seconds $watch.augur.watchdog.deadman_window_s)
    }
    node_exporter_red_hold: (seconds $watch.augur.node_exporter_red_hold_s)
    first_class_hosts: $watch.augur.first_class_hosts
    rules: ($watch.augur.rules | each {|r|
      let match = if (optional $r "host") == null {
        {alertname: $r.alertname}
      } else {
        {alertname: $r.alertname, host: $r.host}
      }
      let rule = {id: $r.id, match: $match, severity: $r.severity}
      let after = (optional $r "escalate_after_s")
      if $after == null {
        $rule
      } else {
        $rule | insert escalate {to: "RED", after: (seconds $after), hosts: "first_class"}
      }
    })
    holds: ($watch.holds | each {|h|
      let hold = {id: $h.id, match: {host: $h.host}, kind: $h.kind}
      let expiry = (optional $h "expires_at")
      if $expiry == null { $hold } else { $hold | insert expires_at $expiry }
    })
  } | yaml_text)

  # scry.config/v0 is TOML: no nulls, and declaration is a plain string.
  let cluster_lines = ($watch.clusters | each {|c| [
    '[[cluster]]'
    $"alias = \"($c.alias)\""
    $"kubeconfig = \"($c.kubeconfig)\""
    $"expected = \"($c.expected)\""
    $"timeout = \"(seconds $c.timeout_s)\""
  ] } | flatten)
  let scry = (([
    'schema = "scry.config/v0"'
    $"declaration = \"($declaration)\""
  ] | append $cluster_lines | str join "\n") + "\n")

  # cubit.config/v0. Anchors are only as long as the world's scan interval.
  let cubit = ({
    apiVersion: "cubit.config/v0"
    host: $watch.cubit.host
    declaration: $declaration
    scan: {interval: (seconds $watch.cubit.scan_interval_s)}
    roots: ($watch.roots | each {|r|
      let root = {alias: $r.alias, path: $r.path, mode: $r.mode}
      let files = (optional $r "max_files")
      let with_files = if $files == null { $root } else { $root | insert max_files $files }
      let duration = (optional $r "max_duration_s")
      if $duration == null { $with_files } else { $with_files | insert max_duration (seconds $duration) }
    })
    volumes: ($watch.volumes | each {|v| {alias: $v.alias, path: $v.path} })
    memory: ({
      enabled: $watch.memory.enabled
      top_owners: $watch.memory.top_owners
    } | insert owner_map ($watch.memory | get --optional owner_map | default {}))
  } | yaml_text)

  # vigil.config/v0. Addresses stay in the off-repo overlay: only ids here.
  let prom_backends = ($watch.backends.prom | each {|p| {id: $p.ref, kind: "prom", vantage: $p.vantage} })
  let grafana_backends = ($watch.backends.grafana | each {|g| {id: $g.ref, kind: "grafana"} })
  let authority_rows = ($watch.vigil.authorities | each {|a|
    {
      id: $a.id
      via: "file"
      path_ref: $a.path_ref
      stale_after: (seconds ($watch.freshness | get $a.id | get stale_after_s))
    }
  })
  let source_rows = ($watch.vigil.sources | each {|s|
    if $s.id == "scry" {
      {id: "scry", via: "file", path_ref: $s.path_ref}
    } else {
      {
        id: "cubit"
        via: $s.via
        stale_after: (seconds $watch.freshness.cubit.stale_after_s)
        hosts: ($s.hosts | each {|h| {slug: $h.slug, token_file: $h.token_file}})
      }
    }
  })
  let vigil = ({
    apiVersion: "vigil.config/v0"
    declaration: $declaration
    listen: $"($watch.vigil.listen_host):($watch.vigil.listen_port)"
    backends: ($prom_backends | append $grafana_backends)
    authorities: $authority_rows
    sources: $source_rows
    queries: ($watch.vigil.queries | each {|q|
      let query = {name: $q.name, backend: $q.backend, expr: $q.expr}
      let timeout = (optional $q "timeout_s")
      let with_timeout = if $timeout == null { $query } else { $query | insert timeout (seconds $timeout) }
      let series = (optional $q "max_series")
      if $series == null { $with_timeout } else { $with_timeout | insert max_series $series }
    })
    freshness: {
      stale_after: (seconds $watch.vigil.freshness.stale_after_s)
      skew_budget: (seconds $watch.vigil.freshness.skew_budget_s)
      declaration_grace_s: $watch.vigil.freshness.declaration_grace_s
    }
    tokens: {
      read_file: $watch.vigil.tokens.read_file
      signal_file: $watch.vigil.tokens.signal_file
      testimony_file: $watch.vigil.tokens.testimony_file
    }
  } | yaml_text)

  let files = {
    "simplex.yaml": $simplex
    "augur-policy.yaml": $augur
    "scry.toml": $scry
    "cubit.yaml": $cubit
    "vigil.yaml": $vigil
  }

  let entries = ($files
    | transpose name content
    | each {|f| {path: $f.name, sha256: ($f.content | hash sha256)}}
    | sort-by path)

  let manifest = ((({
    apiVersion: "vigil.watch-manifest/v0"
    watch_hash: $watch_hash
    declaration: $declaration
    files: $entries
  } | to json --indent 2) | str trim -r) + "\n")

  # Nothing above touched the filesystem. Write only now.
  mkdir $out
  $files | transpose name content | each {|f|
    $f.content | save -f ($out | path join $f.name)
  } | ignore
  $manifest | save -f ($out | path join "manifest.json")

  print $"watch     ($watch_hash)"
  print $"declaration ($declaration)"
  print $"out       ($out | path expand)"
  $entries | each {|e| print $"file      ($e.path) ($e.sha256)"} | ignore
}
