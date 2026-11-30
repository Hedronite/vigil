#!/usr/bin/env bash
# check-vendor.sh: the vendored files must be exactly what their SOURCE says.
#
# Simplex (testdata/simplex/SOURCE):
#   1. schema/simplex.probe.v0.schema.json has the sha256 SOURCE records.
#   2. testdata/simplex holds SOURCE and <case>/{document.json,exit}, nothing else.
#   3. Against the public upstream, byte for byte: the schema at schema_commit,
#      and every case file at documents_commit (upstream testdata/<case>/<file>).
#      So editing a file and its recorded digest together is still caught. A
#      case without a document.json must have none upstream either, so deleting
#      one does not pass.
# A whole Simplex case directory removed here is not detected: raw file fetches
# cannot list the upstream directory.
#
# Augur (testdata/augur/SOURCE):
#   1. Every files: line names a local path, its sha256 and the upstream path,
#      and the local file has that digest.
#   2. testdata/augur holds SOURCE and exactly the listed case files, nothing
#      else, and both schema copies are listed.
#   3. Against the public upstream at commit:, byte for byte, at the upstream
#      path the local path derives: schema/augur.verdict.v0.schema.json is
#      schema/verdict.v0.json, schema/augur.vigil-block.v0.schema.json is
#      schema/vigil-block.v0.json, and testdata/augur/<case>/<file> is
#      testdata/vigil/<case>/<file>. A line cannot point at another file, so
#      editing a file and its recorded digest together is still caught, and a
#      removed case directory fails here because its files are listed.
#
# Cubit (testdata/cubit/SOURCE):
#   1. Every files: line names a local path, its sha256 and the upstream path,
#      and the local file has that digest.
#   2. testdata/cubit holds SOURCE and exactly the listed case files, nothing
#      else, and the scan schema is listed.
#   3. Against the public upstream at commit:, byte for byte, at the upstream
#      path the local path derives: schema/cubit.scan.v0.schema.json is
#      schemas/cubit.scan.v0.schema.json, and testdata/cubit/<case>/<file> is
#      testdata/vigil/<case>/<file>. A line cannot point at another file.
#
# Scry (testdata/scry/SOURCE):
#   1. Every files: line names a local path, its sha256 and the upstream path,
#      and the local file has that digest.
#   2. testdata/scry holds SOURCE and exactly the listed case files, nothing
#      else, and the status schema is listed.
#   3. Against the public upstream at commit:, byte for byte, at the upstream
#      path the local path derives: schema/scry.status.v0.schema.json is
#      schema/scry.status.v0.json, testdata/scry/<case>/status.json is
#      testdata/status/<case>.json, and testdata/scry/<case>/block.json is
#      testdata/vigil/<case>.scry.json. A line cannot point at another file.
#
# Usage: bash scripts/check-vendor.sh [--offline] [--selftest]
#   --offline   skip the upstream half, for a machine with no network. Refused in CI.
#   --selftest  plant mismatches in a throwaway copy and prove each one fails.
# Exit: 0 everything matches, 1 a mismatch, 2 the check could not be made.
set -euo pipefail

raw_base=https://raw.githubusercontent.com
vendor_dir=testdata/simplex
source_file=$vendor_dir/SOURCE
schema=schema/simplex.probe.v0.schema.json
augur_dir=testdata/augur
augur_source=$augur_dir/SOURCE
scry_dir=testdata/scry
scry_source=$scry_dir/SOURCE
cubit_dir=testdata/cubit
cubit_source=$cubit_dir/SOURCE

die() {
  echo "check-vendor: $*" >&2
  exit 2
}

offline=0
selftest=0
for arg in "$@"; do
  case $arg in
    --offline) offline=1 ;;
    --selftest) selftest=1 ;;
    *)
      echo "usage: bash scripts/check-vendor.sh [--offline] [--selftest]" >&2
      exit 2
      ;;
  esac
done
if [ "$offline" -eq 1 ]; then
  if [ -n "${CI:-}" ] || [ -n "${GITHUB_ACTIONS:-}" ]; then
    die "--offline is not allowed in CI: the upstream comparison must run"
  fi
  echo "check-vendor: WARNING: --offline: NOT comparing with the upstream commit" >&2
fi

cd "$(dirname "$0")/.." || die "cannot find the repository root"

if command -v sha256sum >/dev/null 2>&1; then
  digest() { sha256sum <"$1" | cut -d' ' -f1; }
elif command -v shasum >/dev/null 2>&1; then
  digest() { shasum -a 256 <"$1" | cut -d' ' -f1; }
else
  die "neither sha256sum nor shasum is available"
fi

matches() { printf '%s\n' "$1" | LC_ALL=C grep -qE "^($2)\$"; }

# selftest_tmp is global so the EXIT trap can still see it.
selftest_tmp=''
selftest_cleanup() { [ -n "$selftest_tmp" ] && rm -rf "$selftest_tmp"; }

# selftest plants one mismatch at a time in a throwaway copy of the tree and
# requires the copy's check to fail. The upstream cases need the network, so
# they are skipped under --offline.
selftest() {
  local tmp copy fail=0 flags=()
  tmp=$(mktemp -d "${TMPDIR:-/tmp}/check-vendor-selftest.XXXXXX") || die "selftest: mktemp failed"
  selftest_tmp=$tmp
  trap selftest_cleanup EXIT
  [ "$offline" -eq 0 ] || flags=(--offline)
  copy=$tmp/tree

  # fresh: a new copy of the vendored tree and the script under test.
  fresh() {
    rm -rf "$copy"
    mkdir "$copy" || die "selftest: cannot create the copy"
    cp -R schema testdata scripts "$copy/" || die "selftest: cannot copy the tree"
  }
  # expect NAME WANT [offline]: run the copy and compare the exit. A case that
  # only plants a local mismatch runs offline, so the network never decides it;
  # that copy runs with CI unset, because --offline is refused in CI by design.
  # ${flags[@]+...} keeps an empty array safe under set -u in bash 3.2.
  expect() {
    local name=$1 want=$2 mode=${3:-} got=0
    case $mode in
      offline)
        env -u CI -u GITHUB_ACTIONS bash "$copy/scripts/check-vendor.sh" --offline >"$tmp/out" 2>&1 || got=$?
        ;;
      *)
        bash "$copy/scripts/check-vendor.sh" ${flags[@]+"${flags[@]}"} >"$tmp/out" 2>&1 || got=$?
        ;;
    esac
    if [ "$got" -ne "$want" ]; then
      echo "check-vendor-selftest FAIL: $name: exit $got, want $want" >&2
      sed -n 1,5p "$tmp/out" >&2
      fail=1
    else
      echo "check-vendor-selftest ok: $name (exit $got)"
    fi
  }
  # follow SOURCE PATH: rewrite PATH's recorded digest in the copy's SOURCE, so
  # only the upstream comparison can still catch a changed byte.
  follow() {
    local sum
    sum=$(digest "$2")
    sed -E "s#^(  - ${2#"$copy"/} )[0-9a-f]{64}#\1$sum#" "$copy/$1" >"$tmp/source.new" ||
      die "selftest: cannot rewrite the SOURCE copy"
    mv "$tmp/source.new" "$copy/$1"
  }
  simplex_doc=''
  for dir in "$vendor_dir"/*/; do
    if [ -f "$dir/document.json" ]; then
      simplex_doc=$dir/document.json
      break
    fi
  done
  [ -n "$simplex_doc" ] || die "selftest: no vendored Simplex document to plant a change in"

  fresh
  expect "a clean tree" 0

  fresh
  printf ' ' >>"$copy/$simplex_doc"
  expect "a changed Simplex document" 1

  fresh
  printf ' ' >>"$copy/schema/augur.vigil-block.v0.schema.json"
  expect "a changed Augur block schema" 1 offline

  fresh
  printf ' ' >>"$copy/testdata/augur/held-only/block.json"
  expect "a changed Augur case file" 1 offline

  fresh
  : >"$copy/testdata/augur/held-only/extra.json"
  expect "an extra file in a case directory" 1 offline

  fresh
  rm "$copy/testdata/augur/held-only/verdict_entry.json"
  expect "a removed Augur case file" 1 offline

  fresh
  rm -rf "$copy/testdata/augur/held-only"
  expect "a removed Augur case directory" 1 offline

  fresh
  : >"$copy/testdata/augur/stray.json"
  expect "a stray file beside the cases" 1 offline

  fresh
  printf ' ' >>"$copy/schema/scry.status.v0.schema.json"
  expect "a changed Scry status schema" 1 offline
  fresh
  printf ' ' >>"$copy/testdata/scry/green/block.json"
  expect "a changed Scry case file" 1 offline
  fresh
  : >"$copy/testdata/scry/green/extra.json"
  expect "an extra file in a Scry case directory" 1 offline
  fresh
  rm "$copy/testdata/scry/green/status.json"
  expect "a removed Scry case file" 1 offline
  fresh
  rm -rf "$copy/testdata/scry/green"
  expect "a removed Scry case directory" 1 offline
  fresh
  : >"$copy/testdata/scry/stray.json"
  expect "a stray file beside the Scry cases" 1 offline

  fresh
  printf ' ' >>"$copy/schema/cubit.scan.v0.schema.json"
  expect "a changed Cubit scan schema" 1 offline
  fresh
  printf ' ' >>"$copy/testdata/cubit/full/scan.json"
  expect "a changed Cubit scan document" 1 offline
  fresh
  printf ' ' >>"$copy/testdata/cubit/full/block.json"
  expect "a changed Cubit block" 1 offline
  fresh
  : >"$copy/testdata/cubit/full/extra.json"
  expect "an extra file in a Cubit case directory" 1 offline
  fresh
  rm "$copy/testdata/cubit/full/scan.json"
  expect "a removed Cubit case file" 1 offline
  fresh
  rm -rf "$copy/testdata/cubit/full"
  expect "a removed Cubit case directory" 1 offline
  fresh
  : >"$copy/testdata/cubit/stray.json"
  expect "a stray file beside the Cubit cases" 1 offline

  if [ "$offline" -eq 0 ]; then
    fresh
    printf ' ' >>"$copy/testdata/augur/yellow-one-alert/block.json"
    follow "$augur_source" "$copy/testdata/augur/yellow-one-alert/block.json"
    expect "an Augur file and its digest changed together" 1

    fresh
    printf ' ' >>"$copy/schema/augur.verdict.v0.schema.json"
    follow "$augur_source" "$copy/schema/augur.verdict.v0.schema.json"
    expect "an Augur schema and its digest changed together" 1

    fresh
    printf ' ' >>"$copy/testdata/scry/red/status.json"
    follow "$scry_source" "$copy/testdata/scry/red/status.json"
    expect "a Scry file and its digest changed together" 1

    fresh
    printf ' ' >>"$copy/schema/scry.status.v0.schema.json"
    follow "$scry_source" "$copy/schema/scry.status.v0.schema.json"
    expect "a Scry schema and its digest changed together" 1

    fresh
    printf ' ' >>"$copy/testdata/cubit/full/scan.json"
    follow "$cubit_source" "$copy/testdata/cubit/full/scan.json"
    expect "a Cubit file and its digest changed together" 1

    fresh
    printf ' ' >>"$copy/schema/cubit.scan.v0.schema.json"
    follow "$cubit_source" "$copy/schema/cubit.scan.v0.schema.json"
    expect "a Cubit schema and its digest changed together" 1
  else
    echo "check-vendor-selftest ok: skipped the upstream cases (offline)"
  fi

  if [ "$fail" -ne 0 ]; then
    echo "check-vendor-selftest: FAILED" >&2
    exit 1
  fi
  echo "check-vendor-selftest: ok"
  exit 0
}

if [ "$selftest" -eq 1 ]; then
  selftest
fi

failed=0
fail() {
  echo "check-vendor: FAIL: $*" >&2
  failed=1
}

# SOURCE is read strictly: known keys only, each once, and a vendored list that
# names exactly what is checked below.
{ [ -f "$source_file" ] && [ ! -L "$source_file" ]; } || die "$source_file is missing or is not a regular file"
repo='' documents_commit='' schema_commit='' schema_sha256='' vendored=''
seen=' ' in_list=0
while IFS= read -r line || [ -n "$line" ]; do
  line=${line%$'\r'}
  case $line in
    '') continue ;;
    '  - '*)
      [ "$in_list" -eq 1 ] || die "$source_file: a list item outside vendored:"
      vendored="$vendored${line#  - }|"
      continue
      ;;
  esac
  in_list=0
  case $line in
    *:*) key=${line%%:*} ;;
    *) die "$source_file: a line is neither 'key: value' nor a list item" ;;
  esac
  case $key in
    repo | documents_commit | documents_note | schema_commit | schema_sha256 | vendored | excluded | note) ;;
    *) die "$source_file: unknown key '$key'" ;;
  esac
  case $seen in
    *" $key "*) die "$source_file: '$key' appears more than once" ;;
  esac
  seen="$seen$key "
  value=${line#*:}
  value=${value#"${value%%[![:space:]]*}"}
  value=${value%"${value##*[![:space:]]}"}
  case $key in
    repo) repo=$value ;;
    documents_commit) documents_commit=$value ;;
    schema_commit) schema_commit=$value ;;
    schema_sha256) schema_sha256=$value ;;
    vendored)
      [ -z "$value" ] || die "$source_file: vendored takes a list"
      in_list=1
      ;;
  esac
done <"$source_file"

# The values become URLs. A full commit id is required: a branch or tag moves.
matches "$repo" 'Hedronite/[A-Za-z0-9_-][A-Za-z0-9._-]*' || die "$source_file: repo must be a Hedronite repository"
matches "$documents_commit" '[0-9a-f]{40}' || die "$source_file: documents_commit must be 40 hex digits"
matches "$schema_commit" '[0-9a-f]{40}' || die "$source_file: schema_commit must be 40 hex digits"
matches "$schema_sha256" '[0-9a-f]{64}' || die "$source_file: schema_sha256 must be 64 hex digits"
[ "$vendored" = "$schema|$vendor_dir/<case>/document.json|$vendor_dir/<case>/exit|" ] ||
  die "$source_file: the vendored list is not what this script checks"

# Nothing else may be vendored without this script learning to check it.
while IFS= read -r other; do
  fail "$other is vendored but not covered by this script"
done < <(
  for top in schema testdata; do
    [ -d "$top" ] || continue
    find "$top" -type d -name vendor
    find "$top" -name SOURCE ! -path "$source_file" ! -path "$augur_source" ! -path "$scry_source" ! -path "$cubit_source"
  done | LC_ALL=C sort
)

# .DS_Store is the one file a desktop adds by itself.
while IFS= read -r entry; do
  case ${entry#"$vendor_dir"/} in
    SOURCE | .DS_Store | */.DS_Store) ;;
    */*/*) fail "$entry is not part of the vendored layout" ;;
    */document.json | */exit)
      { [ -f "$entry" ] && [ ! -L "$entry" ]; } || fail "$entry is not a regular file"
      ;;
    */*) fail "$entry is not named by $source_file" ;;
    *)
      { [ -d "$entry" ] && [ ! -L "$entry" ] && matches "${entry##*/}" '[a-z0-9][a-z0-9-]*'; } ||
        fail "$entry is not a case directory"
      ;;
  esac
done < <(find "$vendor_dir" -mindepth 1 | LC_ALL=C sort)

{ [ -f "$schema" ] && [ ! -L "$schema" ]; } || die "$schema is missing or is not a regular file"
got=$(digest "$schema")
[ "$got" = "$schema_sha256" ] || fail "$schema has sha256 $got, SOURCE records $schema_sha256"

tmp=$(mktemp -d) || die "mktemp failed"
trap 'rm -rf "$tmp"' EXIT

# fetch COMMIT PATH: leaves the body in $tmp/upstream and prints the status.
# -q ignores any curlrc. No credentials and no redirects: the repository is
# public and the answer must come from this URL.
fetch() {
  curl -q --silent --show-error --proto '=https' --max-redirs 0 \
    --retry 3 --retry-delay 2 --connect-timeout 10 --max-time 60 --max-filesize 5000000 \
    --output "$tmp/upstream" --write-out '%{http_code}' "$raw_base/$repo/$1/$2" ||
    die "cannot fetch $repo at $1: $2"
}

# same COMMIT UPSTREAM_PATH LOCAL: the local file is the upstream file.
same() {
  local status
  [ "$offline" -eq 0 ] || return 0
  rm -f "$tmp/upstream"
  status=$(fetch "$1" "$2")
  case $status in
    200) cmp -s "$tmp/upstream" "$3" || fail "$3 differs from $repo at $1: $2" ;;
    404) fail "$3 does not exist in $repo at $1: $2" ;;
    *) die "cannot fetch $repo at $1: $2 (HTTP $status)" ;;
  esac
}

# absent COMMIT UPSTREAM_PATH LOCAL: upstream has no such file either.
absent() {
  local status
  [ "$offline" -eq 0 ] || return 0
  rm -f "$tmp/upstream"
  status=$(fetch "$1" "$2")
  case $status in
    404) ;;
    200) fail "$3 is missing, but $repo at $1 has $2" ;;
    *) die "cannot fetch $repo at $1: $2 (HTTP $status)" ;;
  esac
}

same "$schema_commit" "$schema" "$schema"

documents=0 exits=0
for dir in "$vendor_dir"/*; do
  { [ -d "$dir" ] && [ ! -L "$dir" ]; } || continue
  name=${dir##*/}
  matches "$name" '[a-z0-9][a-z0-9-]*' || continue # reported above
  if [ -f "$dir/exit" ]; then
    exits=$((exits + 1))
    same "$documents_commit" "testdata/$name/exit" "$dir/exit"
  else
    fail "$dir has no exit file"
  fi
  if [ -f "$dir/document.json" ]; then
    documents=$((documents + 1))
    same "$documents_commit" "testdata/$name/document.json" "$dir/document.json"
  else
    absent "$documents_commit" "testdata/$name/document.json" "$dir/document.json"
  fi
done
# Finding nothing means the check is looking in the wrong place.
[ "$documents" -gt 0 ] || die "no vendored documents under $vendor_dir"

# One manifest per vendor directory: a SOURCE that lists every file as
# "local sha256 upstream". The upstream path is derived from the local one by
# UPSTREAM_FN, so a line cannot point at another file, and DIR holds exactly
# what the list names.
check_manifest() { # TAG SOURCE DIR CASE_RE SCHEMAS UPSTREAM_FN
  local tag=$1 source=$2 dir=$3 case_re=$4 schemas=$5 upstream_fn=$6
  local line key value seen=' ' in_list=0 files='' repo_value commit
  { [ -f "$source" ] && [ ! -L "$source" ]; } || die "$source is missing or is not a regular file"
  while IFS= read -r line || [ -n "$line" ]; do
    line=${line%$'\r'}
    case $line in
      '') continue ;;
      '  - '*)
        [ "$in_list" -eq 1 ] || die "$source: a list item outside files:"
        files="$files${line#  - }|"
        continue
        ;;
    esac
    in_list=0
    case $line in
      *:*) key=${line%%:*} ;;
      *) die "$source: a line is neither 'key: value' nor a list item" ;;
    esac
    case $key in
      repo | commit | note | files) ;;
      *) die "$source: unknown key '$key'" ;;
    esac
    case $seen in
      *" $key "*) die "$source: '$key' appears more than once" ;;
    esac
    seen="$seen$key "
    value=${line#*:}
    value=${value#"${value%%[![:space:]]*}"}
    value=${value%"${value##*[![:space:]]}"}
    case $key in
      repo) repo_value=$value ;;
      commit) commit=$value ;;
      files)
        [ -z "$value" ] || die "$source: files takes a list"
        in_list=1
        ;;
    esac
  done <"$source"

  matches "$repo_value" 'Hedronite/[A-Za-z0-9_-][A-Za-z0-9._-]*' || die "$source: repo must be a Hedronite repository"
  matches "$commit" '[0-9a-f]{40}' || die "$source: commit must be 40 hex digits"
  [ -n "$files" ] || die "$source: files is empty"

  local count=0 listed=' ' schemas_listed=' ' local_path sum upstream_path extra want_upstream got
  repo=$repo_value
  printf '%s' "$files" | tr '|' '\n' >"$tmp/manifest"
  while IFS=' ' read -r local_path sum upstream_path extra; do
    [ -n "$local_path$sum$upstream_path$extra" ] || continue
    want_upstream=$("$upstream_fn" "$local_path") ||
      die "$source: '$local_path' is not a vendored $tag path this script knows"
    [ -z "$extra" ] || die "$source: '$local_path' names more than three fields"
    [ "$upstream_path" = "$want_upstream" ] ||
      die "$source: '$local_path' must come from $want_upstream, not $upstream_path"
    matches "$sum" '[0-9a-f]{64}' || die "$source: '$local_path' has no sha256"
    case $listed in
      *" $local_path "*) die "$source: '$local_path' is listed more than once" ;;
    esac
    listed="$listed$local_path "
    count=$((count + 1))
    case $local_path in
      schema/*) schemas_listed="$schemas_listed$local_path " ;;
    esac
    if [ -f "$local_path" ] && [ ! -L "$local_path" ]; then
      got=$(digest "$local_path")
      [ "$got" = "$sum" ] || fail "$local_path has sha256 $got, SOURCE records $sum"
      same "$commit" "$upstream_path" "$local_path"
    else
      fail "$local_path is missing or is not a regular file"
    fi
  done <"$tmp/manifest"

  # Every schema is listed, and there are cases beside it, or the check is not
  # checking what it claims.
  local want schema_total=0
  for want in $schemas; do
    schema_total=$((schema_total + 1))
    case $schemas_listed in
      *" $want "*) ;;
      *) die "$source: $want is not listed" ;;
    esac
  done
  [ "$count" -gt "$schema_total" ] || die "no vendored $tag cases under $dir"

  # .DS_Store is the one file a desktop adds by itself.
  while IFS= read -r entry; do
    case ${entry#"$dir"/} in
      SOURCE | .DS_Store | */.DS_Store) ;;
      */*/*) fail "$entry is not part of the vendored layout" ;;
      */*)
        if matches "${entry##*/}" "$case_re"; then
          { [ -f "$entry" ] && [ ! -L "$entry" ]; } || fail "$entry is not a regular file"
          case $listed in
            *" $entry "*) ;;
            *) fail "$entry is not named by $source" ;;
          esac
        else
          fail "$entry is not named by $source"
        fi
        ;;
      *)
        { [ -d "$entry" ] && [ ! -L "$entry" ] && matches "${entry##*/}" '[a-z0-9][a-z0-9-]*'; } ||
          fail "$entry is not a case directory"
        ;;
    esac
  done < <(find "$dir" -mindepth 1 | LC_ALL=C sort)

  manifest_count=$count
  manifest_commit=$commit
}

# augur_upstream LOCAL: the one upstream path an Augur vendor file may come from.
augur_upstream() {
  case $1 in
    schema/augur.verdict.v0.schema.json) echo schema/verdict.v0.json ;;
    schema/augur.vigil-block.v0.schema.json) echo schema/vigil-block.v0.json ;;
    "$augur_dir"/*/*)
      local case_name=${1#"$augur_dir"/}
      case_name=${case_name%%/*}
      matches "$case_name" '[a-z0-9][a-z0-9-]*' || return 1
      case ${1##*/} in
        verdict.json | verdict_entry.json | block.json) ;;
        *) return 1 ;;
      esac
      echo "testdata/vigil/$case_name/${1##*/}"
      ;;
    *) return 1 ;;
  esac
}

# scry_upstream LOCAL: the one upstream path a Scry vendor file may come from.
scry_upstream() {
  case $1 in
    schema/scry.status.v0.schema.json) echo schema/scry.status.v0.json ;;
    "$scry_dir"/*/*)
      local case_name=${1#"$scry_dir"/}
      case_name=${case_name%%/*}
      matches "$case_name" '[a-z0-9][a-z0-9-]*' || return 1
      case ${1##*/} in
        status.json) echo "testdata/status/$case_name.json" ;;
        block.json) echo "testdata/vigil/$case_name.scry.json" ;;
        *) return 1 ;;
      esac
      ;;
    *) return 1 ;;
  esac
}

# cubit_upstream LOCAL: the one upstream path a Cubit vendor file may come from.
cubit_upstream() {
  case $1 in
    schema/cubit.scan.v0.schema.json) echo schemas/cubit.scan.v0.schema.json ;;
    "$cubit_dir"/*/*)
      local case_name=${1#"$cubit_dir"/}
      case_name=${case_name%%/*}
      matches "$case_name" '[a-z0-9][a-z0-9-]*' || return 1
      case ${1##*/} in
        scan.json | block.json) echo "testdata/vigil/$case_name/${1##*/}" ;;
        *) return 1 ;;
      esac
      ;;
    *) return 1 ;;
  esac
}

check_manifest Augur "$augur_source" "$augur_dir" 'verdict\.json|verdict_entry\.json|block\.json' \
  "schema/augur.verdict.v0.schema.json schema/augur.vigil-block.v0.schema.json" augur_upstream
augur_count=$manifest_count
augur_commit=$manifest_commit

check_manifest Scry "$scry_source" "$scry_dir" 'status\.json|block\.json' \
  "schema/scry.status.v0.schema.json" scry_upstream
scry_count=$manifest_count
scry_commit=$manifest_commit

check_manifest Cubit "$cubit_source" "$cubit_dir" 'scan\.json|block\.json' \
  "schema/cubit.scan.v0.schema.json" cubit_upstream
cubit_count=$manifest_count
cubit_commit=$manifest_commit

if [ "$failed" -ne 0 ]; then
  echo "check-vendor: FAILED" >&2
  exit 1
fi
summary="schema, $documents documents and $exits exit files"
if [ "$offline" -eq 1 ]; then
  echo "check-vendor: ok (offline: $summary, $augur_count Augur files, $scry_count Scry files and $cubit_count Cubit files present; only the recorded digests compared)"
else
  echo "check-vendor: ok: $summary, $augur_count Augur files, $scry_count Scry files and $cubit_count Cubit files match their upstream commits (schema@${schema_commit:0:12}, cases@${documents_commit:0:12}, augur@${augur_commit:0:12}, scry@${scry_commit:0:12}, cubit@${cubit_commit:0:12})"
fi
