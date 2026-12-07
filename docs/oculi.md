# Oculi

`oculi` is a read-only terminal view of a running `vigil serve`: the overall
label, each authority's verdict, the raising alerts, hosts, sources, Cubit disk
data and the live signals, redrawn as they change.

It reads two routes, `GET /v0/summary` and `GET /v0/signals`, with the read
token. It posts nothing, acknowledges nothing and writes no file.

`oculi` ships in every release from `v0.1.1`, as
`oculi_<version>_<os>_<arch>.tar.gz` beside the `vigil` archives, in the same
`SHA256SUMS` and with its own build provenance attestation. To build it from
this repository instead, use `go build ./cmd/oculi`.

## Usage

```
oculi [flags]     show the summary and the signals until q
oculi --once      print one frame and exit with the summary's code
oculi version     print the version, the commit and the Go runtime
```

| Flag | Meaning |
| --- | --- |
| `--url-file PATH` | the base URL; default `~/.config/vigil/url` |
| `--token-file PATH` | the read token; default `~/.config/vigil/read.token` |
| `--interval D` | the time between fetches, for example `45s`; default `30s`, from `10s` to `10m` |
| `--once` | fetch once, print, exit |

## The two files

Each must be a regular file (not a symlink), owned by you, of mode exactly
`0600`, and hold one line of printable ASCII without spaces. One newline at the
end is trimmed. `oculi` takes the token from the file only: never from a flag
or an environment variable. A refused file is named in the error and its
content never is. When a file cannot be opened at all, the error names its flag
and default location and not the path you typed, which may have been the token.

```console
$ umask 077
$ printf '%s\n' http://vigil.example.invalid:7777 > ~/.config/vigil/url
```

The token goes with every request. Use a plain `http://` URL only over loopback
or an encrypted network; anywhere else it can be read on the way.

## Keys

| Key | Does |
| --- | --- |
| `q`, `ctrl+c` | quit |
| `r` | fetch now; at most once every 10 s |
| `tab` | give the next panel the room |
| `?` | show or close the key help |

## The screen

- The first line is the overall label: `GREEN`, `YELLOW`, `RED`,
  `NONE (no authority readable)`, `NO DATA` before the first answer, or
  `STALE`.
- The second line gives the summary's own time and the time and age of the last
  good fetch.
- A row's `age` counts from now: how old it was when the summary was built,
  plus how long the summary has been on screen. A time later than the summary's
  own reads `clock skew`.
- A failed fetch keeps the last good answer on screen and adds a line saying
  why (below).
- Once the last good answer is older than twice the interval, a `STALE` banner
  takes the place of the overall label and every other colour is dropped. The
  rows are that old answer.
- `declaration drift:` names the witnesses on another declaration.
- Panels, in order: verdicts, alerts (when Augur carries any), hosts, sources,
  Cubit disk (when the summary has it), signals (newest first). An alert row
  shows the target Augur published beside the name, as
  `NodeDiskSpaceWarning (/Volumes/Image)`. A title says
  how many rows there are and, when the screen is short, how many show. The
  worst rows come first, and `>` marks the focused panel.
- A Cubit host that sources call stale keeps its last figures; its rows read
  `stale`. Cubit never colours the overall label.
- Every colour has its word beside it. Setting `NO_COLOR` to anything but the
  empty string turns colour off ([no-color.org](https://no-color.org)).
- Below 80x24 the screen is one line saying so. A line too long for the screen
  loses whole words from its end and ends in `…`.

## `--once`

One frame, every row at full length, no alternate screen. It is coloured only
when stdout is a terminal and `NO_COLOR` is unset or empty.

| Exit | Meaning |
| --- | --- |
| 0 | `overall` GREEN |
| 1 | `overall` YELLOW |
| 2 | `overall` RED |
| 3 | usage or configuration: a bad argument, an `--interval` under the floor, a refused file, or HTTP 401 |
| 4 | `overall` null, or no answer: unreachable, timeout, any other HTTP status |
| 6 | internal, or an answer that is not a `vigil.summary/v0` |

0, 1, 2 and the null 4 print the frame. A failure prints one `oculi:` line on
stderr and nothing on stdout, and never exits 0, 1 or 2. Take a colour only from
a frame on stdout. A failed signal fetch does not change the code; the frame
says so in the signals title.

Without `--once`, `oculi` needs a terminal on stdout and exits 0 when you quit.

## Fetching

A fetch is the summary then the signals, one request at a time: four requests a
minute at the default interval. No fetch starts less than 10 s after the one
before it, whatever asked. A request has a 5 s deadline, redirects are refused,
and proxy variables are ignored.

## Why a fetch failed

The summary's reason is on its own line, `fetch failed: REASON`, followed by
`, showing the last good answer` when there is one. The signals' reason is in
the signals title, `[failed: REASON, list from AGE ago]`. Either keeps its last
good answer.

| Reason | The screen shows | What happened |
| --- | --- | --- |
| `unreachable` | `unreachable` | no connection: refused, unresolved name, reset |
| `timeout` | `timeout` | no full answer within the deadline |
| `body_cap` | `body_cap` | the answer was over 8 MiB |
| `redirect_refused` | `redirect_refused 302` (the status) | the server answered with a redirect |
| `http_status` | `http_status 401` (the status) | any other answer outside 2xx; 401 means the token was refused |
| `schema_major` | `schema_major` | the summary has another `apiVersion` |
| `bad_document` | `bad_document` | the summary is not a `vigil.summary/v0`: not JSON, an unknown or repeated member, a missing list, an unknown colour or state, or a character refused below |
| `signals_decode` | `signals_decode` (signals title) | the list is refused whole: an element is not a `vigil.signal/v0`, or there are more than 256 |

**Characters.** A summary or signal list is refused whole when any of its
strings holds a control character or a line or paragraph separator. Everything
shown comes from those strings, and this keeps a terminal escape sequence from
reaching your screen. The last good answer stays.

Format characters (Unicode category Cf: zero-width spaces and joiners,
direction marks, overrides and isolates, the byte order mark, the soft hyphen)
are not refused. On the screen and in `--once` each is written out as its code,
for example `<U+202E>`, so none of them can hide or reorder what you read. An
emoji made with joiners therefore shows its parts with `<U+200D>` between them.
Ordinary punctuation and letters outside ASCII are shown as sent.

## In a Rex pane

```console
$ rex window new Oculi -- oculi          # its own tab
$ rex split --split=below -- oculi       # under the current pane
```

`oculi` has no code for any terminal multiplexer; it runs in any terminal.

## The terminal libraries

`oculi` draws with Bubble Tea and Lip Gloss, pinned in
[versions.md](versions.md). They are linked into `oculi` only. Bubble Tea
writes a trace or panic file when `TEA_TRACE` or `TEA_DEBUG` is set; `oculi`
clears both before it starts.
