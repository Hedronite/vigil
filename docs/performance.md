# Performance

Measurements and budgets for Vigil, taken from the code in [`bench/`](../bench)
and the reader benchmarks beside each decoder.

## Machine class and conditions

Apple M4, 10 cores, 16 GiB, macOS 26.2, Go 1.27.4, `darwin/arm64`.

**The host was not quiet.** The one-minute load average was between 6 and 29
during the runs, so the timings are marked noisy: they were repeated, and the
ranges below span the repeats. Allocation counts, binary sizes and goroutine
counts do not depend on load.

## Budgets

| Budget | Result |
| --- | --- |
| one-shot `vigil summary` on the full fixture set under 200 ms | **met on later runs; missed once on the first run of a new binary** (finding 2) |
| `GET /v0/summary` p99 under 50 ms with a full store, vendored documents | met: 0.7 to 2.6 ms |
| `GET /v0/summary` p99 under 50 ms with a full store, every document at its cap | **missed: 162 to 194 ms** (finding 1) |
| no goroutine growth after 10,000 requests | met: 24 before and after |
| a body at the 4 MiB cap allocates at most 64 MiB while decoded | met: worst 47.5 MiB |

## One-shot summary

Whole-process wall time of the release-flag binary running
`vigil summary --json` with Simplex, Augur and Scry by file, over every
vendored document of each with the other two held (31 combinations, six runs
each).

| Run | Time |
| --- | --- |
| later runs (185 per measurement): p50 | 6.1 to 12.2 ms |
| later runs: p99 | 12.9 to 21.3 ms |
| later runs: worst | 23.4 ms |
| first run of a newly built binary | 173 to 196 ms, and 216 ms once |

## `GET /v0/summary` over loopback

`vigil serve` with every slot filled: Simplex and Augur pushed, a Scry file and
sixteen pushed Cubit hosts. Requests are sequential on one kept-alive
connection, which is still open when the goroutines are counted.

| | vendored documents | every pushed document at its cap |
| --- | --- | --- |
| pushed | 23 KB in 18 documents | 59 MB in 18 documents |
| summary size | 17 KB | 6.3 MB |
| requests | 10,000 | 1,000 |
| p50 | 0.14 to 0.40 ms | 124 to 128 ms |
| p99 | 0.66 to 2.6 ms | 162 to 194 ms |
| worst | 15 ms | 188 to 227 ms |
| resident set, steady | 21 to 22 MiB | 321 to 324 MiB |
| goroutines, after 10 requests and after the load | 24, 24 | 24, 24 |

## Readers at the cap

A valid document near 4 MiB, decoded once (`BenchmarkReaderAtTheCap`):

| Reader | Time | Allocated | Allocations |
| --- | --- | --- | --- |
| Simplex | 51 to 79 ms | 25 MiB | 181,000 |
| Augur | 41 to 58 ms | 15 MiB | 296,000 |
| Scry | 29 to 45 ms | 4 MiB | under 50 |
| Cubit | 51 to 69 ms | 13 MiB | 517,000 |

The worst shape each reader was given, refused ones included
(`BenchmarkDecodeAtTheCap` in each reader's package):

| Reader | Most allocated | Shape | Slowest |
| --- | --- | --- | --- |
| Simplex | 47.3 MiB | one reason repeated | 99 ms |
| Augur | 47.5 MiB | one alert with very many replicas | 90 ms |
| Scry | 24.1 MiB | unread members under `nodes` | 70 ms |
| Cubit | 20.1 MiB | unread members in a root | 62 ms |

## Combining

`Combine` and encoding, with both authorities, Scry and sixteen Cubit hosts:

| Cubit scans | Time | Allocated | Summary |
| --- | --- | --- | --- |
| the vendored full scan | 24 to 51 µs | 26 KiB | 16 KB |
| 64 roots of 1024 workspaces | 0.40 to 0.74 ms | 400 KiB | 361 KB |

## Binary size

`CGO_ENABLED=0 -trimpath -ldflags "-s -w -buildid="`:

| Target | Bytes |
| --- | --- |
| `linux/amd64` | 8,630,396 |
| `linux/arm64` | 7,995,516 |
| `darwin/arm64` | 8,165,746 |

## Findings

1. **A listener holding documents at their cap misses the read budget.**
   `serve` keeps each pushed Simplex and Augur body and decodes it again for
   every request. At the cap those two decodes take 92 to 137 ms together,
   most of the 124 to 128 ms median; the rest is chiefly writing a 6.3 MB
   summary. A Cubit document is projected once when it is accepted and costs
   nothing to decode on a read. Keeping the decoded Simplex and Augur
   observation at accept would remove the larger part. With documents of
   ordinary size the budget is met by more than fifteen times.
2. **The first start of a new binary can exceed the one-shot budget** on this
   machine class: 216 ms once, 173 to 196 ms in the repeats, against 23 ms at
   worst for every later run. It happens once per binary, not per run.

## Running them

```console
$ go test -run '^$' -bench . -benchmem ./bench
$ go test -run '^$' -bench DecodeAtTheCap -benchmem ./internal/...
$ VIGIL_PERF=1 go test -count=1 -v -run Budget ./bench
```

The last command builds and runs the binary and fails when a budget is missed.
