#!/usr/bin/env nu
# watch/tests/run.nu — the negative and determinism suite for watch/.
#
#   nu watch/tests/run.nu
#
# Part one, negative: every N1, N2 and N3 fixture under watch/tests/ must make
# `nickel export` fail with the rule it targets, and `watch/emit.nu` must exit
# non-zero *without* creating its --out directory or writing a byte into it.
#
# Part two, determinism: two emits of watch/examples/world.ncl into two separate
# directories must be byte-identical across all six files, the manifest's
# `watch_hash` must be the SHA-256 of the compact canonical watch, its
# `declaration` must be `sha256:` plus that hash, every `files[]` digest must
# match the bytes on disk, and every emitted config must carry the declaration.
#
# Exit 0 when everything holds; exit 1 with a list of what did not.

# canon: sort every object key recursively. This is the definition of the
# canonical watch, written here a second time on purpose: the determinism check
# must not trust the emitter's own helper.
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

def main [] {
  let here = $env.FILE_PWD
  let watch = ($here | path dirname)
  let emit = ($watch | path join "emit.nu")
  let world = ($watch | path join "examples/world.ncl")
  let tmp = (mktemp --directory)

  mut failures = []

  # ---- part one: every negative fixture fails, and nothing is written -------
  let cases = [
    {file: "n1-float.ncl", rule: "N1 whole-number duration", expect: "whole number greater than zero"}
    {file: "n2-port-18080.ncl", rule: "N2 denied port 18080", expect: "18080 is Simplex's denied port"}
    {file: "n3-freshness.ncl", rule: "N3(a) stale_after_s >= 2 * interval_s", expect: "at least 2 * interval_s"}
    {file: "n3-unknown-host.ncl", rule: "N3(b) Augur hold host exists", expect: "is not in hosts[]"}
    {file: "n3-path-ref.ncl", rule: "N3(c) Vigil path_ref matches producer out", expect: "path_ref must equal producers[]"}
    {file: "n3-hold-expiry.ncl", rule: "N3(d) hold expiry is RFC 3339 UTC", expect: "RFC 3339 UTC timestamp"}
    {file: "n3-cubit-push-slug.ncl", rule: "N3(e) Cubit push host slug <= 26", expect: "at most 26 characters"}
  ]

  for case in $cases {
    let fixture = ($here | path join $case.file)
    let exported = (^nickel export --format json $fixture | complete)
    if $exported.exit_code == 0 {
      $failures = ($failures | append $"($case.file): nickel export succeeded; ($case.rule) did not fire")
    } else if not ($exported.stderr | str contains $case.expect) {
      $failures = ($failures | append $"($case.file): export failed for the wrong reason; wanted '($case.expect)'")
    } else {
      print $"PASS  ($case.file)  fails export: ($case.rule)"
    }

    # The emitter must stop on the same violation, before any output exists.
    let absent = ($tmp | path join $"absent-($case.file | str replace '.ncl' '')")
    let run = (^nu $emit $fixture --out $absent | complete)
    if $run.exit_code == 0 {
      $failures = ($failures | append $"($case.file): emit.nu exited 0 on a broken world")
    } else if ($absent | path exists) {
      $failures = ($failures | append $"($case.file): emit.nu created its --out directory before failing")
    } else {
      print $"PASS  ($case.file)  emit writes nothing"
    }

    # A directory that already exists must stay empty.
    let present = ($tmp | path join $"present-($case.file | str replace '.ncl' '')")
    mkdir $present
    let run2 = (^nu $emit $fixture --out $present | complete)
    let written = (ls $present | length)
    if $run2.exit_code == 0 or $written != 0 {
      $failures = ($failures | append $"($case.file): emit.nu wrote ($written) file(s) into an existing directory")
    } else {
      print $"PASS  ($case.file)  existing --out stays empty"
    }
  }

  # A positive control: the example world must export.
  let good = (^nickel export --format json $world | complete)
  if $good.exit_code != 0 {
    $failures = ($failures | append $"examples/world.ncl: export failed: ($good.stderr | str trim)")
  } else {
    print "PASS  examples/world.ncl  exports"
  }

  # ---- part two: two emits are byte-identical and self-describing ----------
  let first = ($tmp | path join "a")
  let second = ($tmp | path join "b")
  let run_a = (^nu $emit $world --out $first | complete)
  let run_b = (^nu $emit $world --out $second | complete)
  if $run_a.exit_code != 0 or $run_b.exit_code != 0 {
    $failures = ($failures | append $"emit failed: ($run_a.stderr | str trim) ($run_b.stderr | str trim)")
  } else {
    let names = [
      "simplex.yaml"
      "augur-policy.yaml"
      "scry.toml"
      "cubit.yaml"
      "vigil.yaml"
      "manifest.json"
    ]
    let listed = (ls $first | get name | each {|p| $p | path basename } | sort)
    if ($listed != ($names | sort)) {
      $failures = ($failures | append $"emit wrote ($listed | to json --raw), not the six files")
    }
    for name in $names {
      let a = (open --raw ($first | path join $name))
      let b = (open --raw ($second | path join $name))
      if $a != $b {
        $failures = ($failures | append $"($name) differs between two emits")
      }
    }
    if ($failures | is-empty) {
      print "PASS  six files identical across two emits"
    }

    let manifest = (open --raw ($first | path join "manifest.json") | from json)
    let canonical = (canon ($good.stdout | from json) | to json --raw)
    let want = ($canonical | hash sha256)

    if $manifest.apiVersion != "vigil.watch-manifest/v0" {
      $failures = ($failures | append "manifest.json has the wrong apiVersion")
    }
    if $manifest.watch_hash != $want {
      $failures = ($failures | append $"manifest watch_hash is not sha256(canonical watch): got ($manifest.watch_hash), want ($want)")
    } else {
      print $"PASS  watch_hash is the sha256 of the canonical watch: ($want)"
    }
    if $manifest.declaration != $"sha256:($want)" {
      $failures = ($failures | append $"manifest declaration is not sha256: + watch_hash")
    } else {
      print "PASS  declaration is sha256: joined to watch_hash"
    }

    for entry in $manifest.files {
      let bytes = (open --raw ($first | path join $entry.path))
      if ($bytes | hash sha256) != $entry.sha256 {
        $failures = ($failures | append $"manifest digest for ($entry.path) does not match the bytes")
      }
    }
    let manifest_paths = ($manifest.files | get path)
    if $manifest_paths != ($names | where $it != "manifest.json" | sort) {
      $failures = ($failures | append "manifest files[] is not the sorted list of the five configs")
    } else {
      print "PASS  manifest files[] digests match the bytes"
    }

    # Every config carries the declaration where its contract supports one.
    for name in ($names | where $it != "manifest.json") {
      let text = (open --raw ($first | path join $name))
      if not ($text | str contains $manifest.declaration) {
        $failures = ($failures | append $"($name) does not carry the declaration")
      }
    }
    if ($failures | is-empty) {
      print "PASS  all five configs carry the declaration"
    }
  }

  rm -rf $tmp

  if not ($failures | is-empty) {
    print -e "FAIL"
    $failures | each {|f| print -e $"  - ($f)"} | ignore
    error make {msg: $"($failures | length) check(s) failed"}
  }
  print "OK  watch/tests: 7 negative fixtures, determinism and declaration checks"
}
