#!/usr/bin/env bash
# scripts/depguard-selftest.sh: prove the depguard rules in .golangci.yml bite.
#
# Works on a throwaway copy of the tree, so the checkout is never touched.
# Needs golangci-lint v2 and go on PATH, and network access to fetch the
# schema validator module into the copy.
#
# Expects:
#   os/exec in a non-test file              -> depguard finding
#   jsonschema in a non-test file           -> depguard finding
#   jsonschema in a _test.go file           -> no depguard finding
#   os/exec in a _test.go file              -> no depguard finding
#   net/http in a non-test file             -> depguard finding
#   net/http/httputil in a non-test file   -> depguard finding (subpackages too)
#   net/http in internal/httpx (non-test)   -> no depguard finding
#   net/http in a _test.go file             -> no depguard finding
#   charm.land in a package outside oculi   -> depguard finding
#   charm.land in cmd/vigil                 -> depguard finding
#   charm.land in internal/oculi/feed       -> depguard finding
#   charmbracelet in a package outside it   -> depguard finding
#   charm.land in a _test.go file outside   -> depguard finding
#   charm.land in internal/oculi/ui         -> no depguard finding
#   charm.land in cmd/oculi                 -> no depguard finding
#   the oculi screen in another package     -> depguard finding
#   the oculi screen in cmd/vigil           -> depguard finding
#   the oculi screen in cmd/oculi           -> no depguard finding
#   the oculi screen in internal/oculi/feed -> no depguard finding
#   a module oculi adds, not a Charm one    -> depguard finding
#   golang.org/x/sys in cmd/vigil           -> depguard finding
#   charm.land in a nested cmd/oculi        -> depguard finding
#   charm.land in a nested oculi/ui         -> depguard finding
#   the screen in a nested cmd/oculi        -> depguard finding
#
# Exit: 0 every case behaves, 1 a rule is wrong, 2 setup failed.

set -u
set -o pipefail

cd "$(dirname "$0")/.." || exit 2
root=$(pwd)
tmp=$(mktemp -d "${TMPDIR:-/tmp}/depguard-selftest.XXXXXX") || exit 2
trap 'rm -rf "$tmp"' EXIT

mkdir "$tmp/tree"
cp go.mod .golangci.yml "$tmp/tree/" || exit 2
[ -f go.sum ] && cp go.sum "$tmp/tree/"
mkdir -p "$tmp/tree/internal/probe" "$tmp/tree/internal/httpx" "$tmp/tree/internal/server"
mkdir -p "$tmp/tree/cmd/vigil" "$tmp/tree/cmd/oculi" "$tmp/tree/internal/oculi/ui" "$tmp/tree/internal/oculi/feed"
# Directories that end like the exempt ones without being them.
mkdir -p "$tmp/tree/internal/probe/cmd/oculi" "$tmp/tree/internal/probe/internal/oculi/ui"
cd "$tmp/tree" || exit 2

mod=$(awk '$1=="module"{print $2}' go.mod)
validator=github.com/santhosh-tekuri/jsonschema/v6

if ! go get "$validator@v6.0.3" >"$tmp/get.log" 2>&1; then
	echo "depguard-selftest: could not fetch the validator module" >&2
	cat "$tmp/get.log" >&2
	exit 2
fi

# Output is captured before grep: with pipefail, "grep -q" closing the pipe
# early would make a real finding read as a failed pipeline.
lint_has_depguard() {
	local out
	out=$(golangci-lint run --enable-only depguard ./... 2>&1)
	case "$out" in *'(depguard)'*) return 0 ;; esac
	return 1
}

fail=0
expect_hit() { # label
	if ! lint_has_depguard; then
		echo "depguard-selftest FAIL: $1 was not rejected"
		fail=1
	else
		echo "depguard-selftest ok: $1 rejected"
	fi
}
expect_clean() { # label
	if lint_has_depguard; then
		echo "depguard-selftest FAIL: $1 was rejected but is allowed there"
		fail=1
	else
		echo "depguard-selftest ok: $1 allowed"
	fi
}
reset() {
	rm -f internal/probe/*.go internal/httpx/*.go internal/server/*.go
	rm -f cmd/vigil/*.go cmd/oculi/*.go internal/oculi/ui/*.go internal/oculi/feed/*.go
	rm -f internal/probe/cmd/oculi/*.go internal/probe/internal/oculi/ui/*.go
}

reset
printf 'package probe\n\nimport _ "os/exec"\n' >internal/probe/probe.go
expect_hit "os/exec in a non-test file"

reset
printf 'package probe\n\nimport _ "%s"\n' "$validator" >internal/probe/probe.go
expect_hit "jsonschema in a non-test file"

reset
printf 'package probe\n' >internal/probe/probe.go
printf 'package probe\n\nimport _ "%s"\n' "$validator" >internal/probe/probe_test.go
expect_clean "jsonschema in a _test.go file"

reset
printf 'package probe\n' >internal/probe/probe.go
printf 'package probe\n\nimport _ "os/exec"\n' >internal/probe/probe_test.go
expect_clean "os/exec in a _test.go file"

reset
printf 'package probe\n\nimport _ "net/http"\n' >internal/probe/probe.go
expect_hit "net/http in a non-test file outside internal/httpx"

reset
printf 'package probe\n\nimport _ "net/http/httputil"\n' >internal/probe/probe.go
expect_hit "net/http/httputil in a non-test file outside internal/httpx"

reset
printf 'package httpx\n\nimport _ "net/http"\n' >internal/httpx/probe.go
expect_clean "net/http in internal/httpx"

reset
printf 'package server\n\nimport _ "net/http"\n' >internal/server/probe.go
expect_clean "net/http in internal/server"

reset
printf 'package probe\n' >internal/probe/probe.go
printf 'package probe\n\nimport _ "net/http"\n' >internal/probe/probe_test.go
expect_clean "net/http in a _test.go file"

tea=charm.land/bubbletea/v2

reset
printf 'package probe\n\nimport _ "%s"\n' "$tea" >internal/probe/probe.go
expect_hit "charm.land in a package outside oculi"

reset
printf 'package main\n\nimport _ "%s"\n\nfunc main() {}\n' "$tea" >cmd/vigil/main.go
expect_hit "charm.land in cmd/vigil"

reset
printf 'package feed\n\nimport _ "charm.land/lipgloss/v2"\n' >internal/oculi/feed/probe.go
expect_hit "charm.land in internal/oculi/feed"

reset
printf 'package probe\n\nimport _ "github.com/charmbracelet/x/term"\n' >internal/probe/probe.go
expect_hit "charmbracelet in a package outside oculi"

reset
printf 'package probe\n' >internal/probe/probe.go
printf 'package probe\n\nimport _ "%s"\n' "$tea" >internal/probe/probe_test.go
expect_hit "charm.land in a _test.go file outside oculi"

reset
printf 'package ui\n\nimport _ "%s"\n' "$tea" >internal/oculi/ui/probe.go
expect_clean "charm.land in internal/oculi/ui"

reset
printf 'package main\n\nimport _ "%s"\n\nfunc main() {}\n' "$tea" >cmd/oculi/main.go
expect_clean "charm.land in cmd/oculi"

screen="$mod/internal/oculi/ui"
stub() { printf 'package ui\n' >internal/oculi/ui/stub.go; }

reset
stub
printf 'package probe\n\nimport _ "%s"\n' "$screen" >internal/probe/probe.go
expect_hit "the oculi screen in another package"

reset
stub
printf 'package main\n\nimport _ "%s"\n\nfunc main() {}\n' "$screen" >cmd/vigil/main.go
expect_hit "the oculi screen in cmd/vigil"

reset
stub
printf 'package main\n\nimport _ "%s"\n\nfunc main() {}\n' "$screen" >cmd/oculi/main.go
expect_clean "the oculi screen in cmd/oculi"

reset
stub
printf 'package feed\n\nimport _ "%s"\n' "$screen" >internal/oculi/feed/probe.go
expect_clean "the oculi screen in internal/oculi/feed"

reset
printf 'package probe\n\nimport _ "github.com/rivo/uniseg"\n' >internal/probe/probe.go
expect_hit "a module oculi adds, not a Charm one"

reset
printf 'package main\n\nimport _ "golang.org/x/sys/unix"\n\nfunc main() {}\n' >cmd/vigil/main.go
expect_hit "golang.org/x/sys in cmd/vigil"

reset
printf 'package oculi\n\nimport _ "%s"\n' "$tea" >internal/probe/cmd/oculi/probe.go
expect_hit "charm.land in a nested cmd/oculi"

reset
printf 'package ui\n\nimport _ "%s"\n' "$tea" >internal/probe/internal/oculi/ui/probe.go
expect_hit "charm.land in a nested oculi/ui"

reset
stub
printf 'package oculi\n\nimport _ "%s"\n' "$screen" >internal/probe/cmd/oculi/probe.go
expect_hit "the screen in a nested cmd/oculi"

# The real tree must be clean under the same rules.
reset
cd "$root" || exit 2
if lint_has_depguard; then
	echo "depguard-selftest FAIL: the real tree violates depguard"
	fail=1
fi

exit "$fail"
