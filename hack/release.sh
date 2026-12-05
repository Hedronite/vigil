#!/usr/bin/env bash
# Build the release assets for one tag into ./dist: for vigil and for oculi, a
# stripped, reproducible binary and a deterministic .tar.gz per target, plus one
# SHA256SUMS over all of them.
#
#   hack/release.sh v0.1.0
#
# Reproducible means: the same commit and the same Go release give the same
# bytes on any machine. A binary carries its commit, so "the same commit" is
# exact: build the tag commit itself, not a branch, a merge commit or a tarball
# of it. Inputs that could differ are pinned or refused here: the Go release
# (the toolchain line of go.mod), cgo off, -trimpath, an empty build id, an
# explicit GOAMD64 and GOARM64, a clean checkout (so the version control stamp
# is the commit and never "modified"), and archive metadata taken from the
# commit. No build date, host name or path is embedded.
#
# The tag does not have to exist yet: CI runs this with a throwaway tag to prove
# two builds hash the same. The release workflow checks that the tag points at
# HEAD, on main, before it calls this.
set -euo pipefail

die() { echo "release.sh: $*" >&2; exit 1; }

tag="${1:-}"
[[ -n "$tag" ]] || die "usage: hack/release.sh <tag>  (for example v0.1.0)"
[[ "$tag" =~ ^v[0-9]+\.[0-9]+\.[0-9]+(-[0-9A-Za-z.-]+)?$ ]] || die "tag must look like v1.2.3 or v1.2.3-rc.1"
ver="${tag#v}"

cd "$(git rev-parse --show-toplevel)"
[[ -z "$(git status --porcelain)" ]] || die "working tree is not clean; build from a clean checkout"
commit="$(git rev-parse HEAD)"
mtime="$(git log -1 --format=%ct HEAD)"

toolchain="$(awk '$1 == "toolchain" { print $2; exit }' go.mod)"
[[ -n "$toolchain" ]] || die "no toolchain directive in go.mod"
# Exactly the toolchain go.mod names, downloaded if needed; never a newer local
# one.
export GOTOOLCHAIN="$toolchain"
export CGO_ENABLED=0 GOFLAGS=-mod=readonly GOAMD64=v1 GOARM64=v8.0
unset GOEXPERIMENT GOFIPS140 GOWORK GOOS GOARCH

targets=("linux/amd64" "linux/arm64" "darwin/arm64")
# Each is ./cmd/<name> and gets its own archive. Both are built, stamped and
# checked the same way.
commands=("vigil" "oculi")

{
  echo "release.sh: tag=${tag} commit=${commit}"
  echo "release.sh: $(go version)"
} >&2

rm -rf dist
mkdir -p dist
work="$(mktemp -d)"
trap 'rm -rf "$work"' EXIT
go build -o "$work/mkarchive" ./hack/mkarchive

for t in "${targets[@]}"; do
  os="${t%/*}"
  arch="${t#*/}"
  for cmd in "${commands[@]}"; do
    name="${cmd}_${ver}_${os}_${arch}"
    GOOS="$os" GOARCH="$arch" go build -trimpath -buildvcs=true -ldflags="-s -w -buildid= -X main.version=${tag}" -o "dist/${name}" "./cmd/${cmd}"

    info="$(go version -m "dist/${name}")"
    grep -q "vcs.revision=${commit}\$" <<<"$info" || die "${name}: vcs.revision is not ${commit}"
    grep -q "vcs.modified=false\$" <<<"$info" || die "${name}: vcs.modified is not false"
    grep -q "CGO_ENABLED=0\$" <<<"$info" || die "${name}: not a cgo-free build"

    "$work/mkarchive" -out "dist/${name}.tar.gz" -dir "$name" -mtime "$mtime" -exec "$cmd" \
      "${cmd}=dist/${name}" "LICENSE=LICENSE" "README.md=README.md"
  done
done

if command -v sha256sum >/dev/null 2>&1; then
  hash() { sha256sum "$@"; }
else
  hash() { shasum -a 256 "$@"; }
fi
# Sums are computed inside dist/ so the names are bare and `sha256sum -c` works
# from there; the list is sorted in the C locale so it is the same everywhere.
(
  cd dist
  export LC_ALL=C
  hash -- * >"$work/SHA256SUMS"
)
mv "$work/SHA256SUMS" dist/SHA256SUMS
echo "release.sh: wrote $(find dist -type f | wc -l | tr -d ' ') files into dist/" >&2
cat dist/SHA256SUMS
