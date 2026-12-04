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
| one-shot `vigil summary` on the full fixture set under 200 ms, warm | met: worst 23.4 ms |
| `GET /v0/summary` p99 under 50 ms with a full store, vendored documents | met: 0.3 to 2.6 ms |
| `GET /v0/summary` p99 under 50 ms with a full store, every pushed document at its cap | met: 19.6 to 40.6 ms |
| `GET /v0/summary` p99 under 50 ms, the authorities and Scry read from files at their cap | met: 20.1 to 43.9 ms, and 25.3 to 42.9 ms while the files are unsettled |
| the one read that follows a change to every file at the cap | **133 to 139 ms** ([below](#the-read-after-a-file-changes)) |
| no goroutine growth after 10,000 requests | met: 24 before and after |
| a body at the 4 MiB cap allocates at most 64 MiB while decoded | met: worst 57.0 MiB |

## One-shot summary

Whole-process wall time of the release-flag binary running
`vigil summary --json` with Simplex, Augur and Scry by file, over every
vendored document of each with the other two held (31 combinations, six runs
each).

| Run | Time |
| --- | --- |
| **warm** (185 per measurement), held to the budget: p50 | 6.1 to 12.2 ms |
| warm: p99 | 11.3 to 21.3 ms |
| warm: worst | 23.4 ms |
| **cold**: the first run of a newly built binary, recorded and not budgeted | 173 to 199 ms, and 216 ms once |

The cold run includes the operating system's first-launch scan of a new
binary. It happens once for each binary, not for each run.

## `GET /v0/summary` over loopback

`vigil serve` with every slot filled: Simplex, Augur, a Scry file and sixteen
pushed Cubit hosts. Requests are sequential on one kept-alive connection, which
is still open when the goroutines are counted.

| | vendored documents, pushed | pushed, at the cap | read from files, at the cap |
| --- | --- | --- | --- |
| pushed | 23 KB | 59 MB | 50 MB (Cubit only) |
| summary size | 17 KB | 6.3 MB | 6.3 MB |
| requests | 10,000 | 1,000 | 1,000 |
| p50 | 0.09 to 0.40 ms | 15 to 28 ms | 15 to 27 ms |
| p99 | 0.28 to 2.6 ms | 19.6 to 40.6 ms | 20.1 to 43.9 ms |
| worst | 15 ms | 112 ms | 88 ms |
| resident set, steady | 21 to 23 MiB | 345 to 360 MiB | 335 to 355 MiB |
| goroutines, after 10 requests and after the load | 24, 24 | 24, 24 | 24, 24 |

The cap cases leave 6 to 30 ms of the 50 ms budget on this busy host. Most of what remains is
combining and writing a 6.3 MB summary, nearly all of it Simplex's host list.

## How reads stay inside the budget

`serve` decodes a pushed document once, when it accepts it, and keeps what a
summary takes from it; no read hashes a stored body again; and a file whose
device, inode, size, modification and change times are unchanged is not opened.
For a second after a file is written it is read and hashed on every request,
and decoded only if its bytes differ: reads in that second take about 7 ms
longer at the cap.
Before this, a read decoded every Simplex and Augur document, and the Scry
file, on every request: p99 was 162 to 194 ms with pushed documents at the cap
and 267 ms with files at the cap.

## The read after a file changes

In file mode the first read after a document changes decodes it. With Simplex,
Augur and Scry all replaced at the cap, that one read took 133 to 139 ms; each
file costs about its reader's time below. A reader that asks less often than
the producers write pays it on every read. Pushed documents do not have this
cost, because they are decoded when they are accepted. At ordinary document
sizes the whole read stays within a few milliseconds.

## Readers at the cap

A valid document near 4 MiB, decoded once (`BenchmarkReaderAtTheCap`):

| Reader | Time | Allocated | Allocations |
| --- | --- | --- | --- |
| Simplex | 50 to 79 ms | 31 MiB | 362,000 |
| Augur | 40 to 58 ms | 23 MiB | 423,000 |
| Scry | 29 to 45 ms | 4 MiB | under 50 |
| Cubit | 51 to 69 ms | 13 MiB | 517,000 |

The worst shape each reader was given, refused ones included. The times, and the
Scry and Cubit allocations, are from `BenchmarkDecodeAtTheCap` in each reader's
package. The Simplex and Augur allocations are from a denser list than that
benchmark builds, the shortest distinct strings there are, which puts the most
elements into 4 MiB; the benchmark's own longest lists allocate 55.0 and
56.9 MiB.

| Reader | Most allocated | Shape | Slowest |
| --- | --- | --- | --- |
| Simplex | 56.9 MiB | one host with very many reasons | 110 ms |
| Augur | 57.0 MiB | one alert with very many replicas | 95 ms |
| Scry | 24.1 MiB | unread members under `nodes` | 70 ms |
| Cubit | 20.1 MiB | unread members in a root | 62 ms |

The same dense lists refused at their last element, for a repeat or a bad
string, allocate 47.6 MiB (Simplex) and 47.7 MiB (Augur), the most of any
refused shape measured.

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
| `linux/amd64` | 8,646,780 |
| `linux/arm64` | 7,995,516 |
| `darwin/arm64` | 8,199,474 |

## Running them

```console
$ go test -run '^$' -bench . -benchmem ./bench
$ go test -run '^$' -bench DecodeAtTheCap -benchmem ./internal/...
$ VIGIL_PERF=1 go test -count=1 -v -run Budget ./bench
```

The last command builds and runs the binary and fails when a budget is missed.
