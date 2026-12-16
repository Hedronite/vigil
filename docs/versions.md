# Pinned versions

No floating versions: `go.mod` pins every module, CI pins every action by commit
SHA. Update a row here in the same change that moves a pin; tests in `hack/`
check that this page and the files agree. Dependabot is declined: pins move by
hand.

## Go and modules

| What | Pin | Where |
| --- | --- | --- |
| Go language floor | `1.27.0` | `go.mod` (`go`) |
| Go release that builds and ships | `1.27.5` | `go.mod` (`toolchain`) |
| `github.com/Hedronite/simplex` | `v0.1.3-0.20261216003008-f4905869d1d7` | `go.mod` |
| `github.com/spf13/cobra` | `v1.10.2` | `go.mod` |
| `go.yaml.in/yaml/v3` | `v3.0.6` | `go.mod` |
| `github.com/santhosh-tekuri/jsonschema/v6` | `v6.0.3` | `go.mod`, used by tests only |

## Modules of `oculi`

Linked into `oculi` and never into `vigil`: depguard keeps the terminal
libraries inside `cmd/oculi` and `internal/oculi/ui`, and a test lists what
each binary links.

| Module | Pin | Where |
| --- | --- | --- |
| `charm.land/bubbletea/v2` | `v2.2.0` | `go.mod`, direct |
| `charm.land/lipgloss/v2` | `v2.1.1` | `go.mod`, direct |
| `github.com/charmbracelet/colorprofile` | `v0.4.3` | `go.mod`, indirect |
| `github.com/charmbracelet/ultraviolet` | `v0.0.0-20261008173134-6b8d4baf91b4` | `go.mod`, indirect |
| `github.com/charmbracelet/x/ansi` | `v0.12.0` | `go.mod`, direct |
| `github.com/charmbracelet/x/term` | `v0.2.2` | `go.mod`, direct |
| `github.com/charmbracelet/x/termios` | `v0.1.1` | `go.mod`, indirect |
| `github.com/charmbracelet/x/windows` | `v0.2.2` | `go.mod`, indirect |
| `github.com/clipperhouse/displaywidth` | `v0.11.0` | `go.mod`, indirect |
| `github.com/clipperhouse/uax29/v2` | `v2.7.0` | `go.mod`, indirect |
| `github.com/lucasb-eyer/go-colorful` | `v1.4.1` | `go.mod`, indirect |
| `github.com/mattn/go-runewidth` | `v0.0.30` | `go.mod`, indirect |
| `github.com/muesli/cancelreader` | `v0.2.2` | `go.mod`, indirect |
| `github.com/rivo/uniseg` | `v0.4.7` | `go.mod`, indirect |
| `github.com/xo/terminfo` | `v1.0.0` | `go.mod`, indirect |
| `golang.org/x/sync` | `v0.24.0` | `go.mod`, indirect |
| `golang.org/x/sys` | `v0.47.0` | `go.mod`, indirect |
| `golang.org/x/text` | `v0.43.0` | `go.mod`, indirect |

## Tools

| Tool | Pin | Where |
| --- | --- | --- |
| golangci-lint | `v2.15.0` | `ci.yml`; `go-tops.yml` and `go-tops-deep.yml` install it by checksum for the gate, whose copy is pinned by checksum in `go-tops.lock` |
| govulncheck | `v1.9.0` | `ci.yml` |
| Go-TOPS | protocol `1.0.0` | `go-tops.yaml`, `go-tops.lock`, `tools/go.mod` |

## Actions

| Action | Release | Commit | Used in |
| --- | --- | --- | --- |
| `actions/checkout` | v7.0.1 | `3d3c42e5aac5ba805825da76410c181273ba90b1` | `ci.yml`, `go-tops.yml`, `go-tops-deep.yml`, `go-tops-release.yml`, `release.yml` |
| `actions/setup-go` | v7.0.0 | `b7ad1dad31e06c5925ef5d2fc7ad053ef454303e` | `ci.yml`, `release.yml` |
| `actions/setup-go` | v7.1.0 | `d8cbb8045d7f43706b9177cceb36c1f91a6644d5` | `go-tops.yml`, `go-tops-deep.yml`, `go-tops-release.yml` |
| `actions/upload-artifact` | v7.0.2 | `cf430e030ddbb5b0abf93d22962f4752f3646cd9` | `ci.yml`, `go-tops.yml`, `go-tops-deep.yml`, `go-tops-release.yml` |
| `actions/download-artifact` | v8.0.2 | `9000827ccba6bdab643e8b6fd33ac0654aef8333` | `go-tops-deep.yml` |
| `actions/attest-build-provenance` | v4.2.2 | `4d101475d8b20a2381f78447822ac1eab6504dd8` | `release.yml` |

## Release builds

`hack/release.sh` builds with exactly the Go release `go.mod` names
(`GOTOOLCHAIN`), so moving the toolchain moves every release. It is the only
place the build flags live: `CGO_ENABLED=0`, `-trimpath`, `-buildvcs=true`,
`-ldflags "-s -w -buildid= -X main.version=<tag>"`, `GOAMD64=v1`,
`GOARM64=v8.0`. The archive writer (`hack/mkarchive`) is standard library only,
so a release adds no tool.

It builds `vigil` and `oculi` for `linux/amd64`, `linux/arm64` and
`darwin/arm64`, one archive for each command and target, all listed in one
`SHA256SUMS`.
