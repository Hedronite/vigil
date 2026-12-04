# Pinned versions

No floating versions: `go.mod` pins every module, CI pins every action by commit
SHA. Update a row here in the same change that moves a pin; tests in `hack/`
check that this page and the files agree. Dependabot is declined: pins move by
hand.

## Go and modules

| What | Pin | Where |
| --- | --- | --- |
| Go language floor | `1.27.0` | `go.mod` (`go`) |
| Go release that builds and ships | `1.27.4` | `go.mod` (`toolchain`) |
| `github.com/spf13/cobra` | `v1.10.2` | `go.mod` |
| `go.yaml.in/yaml/v3` | `v3.0.6` | `go.mod` |
| `github.com/santhosh-tekuri/jsonschema/v6` | `v6.0.3` | `go.mod`, used by tests only |

## Tools

| Tool | Pin | Where |
| --- | --- | --- |
| golangci-lint | `v2.15.0` | `ci.yml`; the gate's copy is pinned by checksum in `go-tops.lock` |
| govulncheck | `v1.9.0` | `ci.yml` |
| Go-TOPS | protocol `0.4.7` | `go-tops.yaml`, `go-tops.lock`, `tools/go.mod` |

## Actions

| Action | Release | Commit | Used in |
| --- | --- | --- | --- |
| `actions/checkout` | v7.0.1 | `3d3c42e5aac5ba805825da76410c181273ba90b1` | `ci.yml`, `go-tops.yml`, `release.yml` |
| `actions/setup-go` | v7.0.0 | `b7ad1dad31e06c5925ef5d2fc7ad053ef454303e` | `ci.yml`, `release.yml` |
| `actions/setup-go` | v7.1.0 | `d8cbb8045d7f43706b9177cceb36c1f91a6644d5` | `go-tops.yml` |
| `actions/upload-artifact` | v7.0.2 | `cf430e030ddbb5b0abf93d22962f4752f3646cd9` | `ci.yml`, `go-tops.yml` |
| `actions/attest-build-provenance` | v4.2.2 | `4d101475d8b20a2381f78447822ac1eab6504dd8` | `release.yml` |

## Release builds

`hack/release.sh` builds with exactly the Go release `go.mod` names
(`GOTOOLCHAIN`), so moving the toolchain moves every release. It is the only
place the build flags live: `CGO_ENABLED=0`, `-trimpath`, `-buildvcs=true`,
`-ldflags "-s -w -buildid= -X main.version=<tag>"`, `GOAMD64=v1`,
`GOARM64=v8.0`. The archive writer (`hack/mkarchive`) is standard library only,
so a release adds no tool.
