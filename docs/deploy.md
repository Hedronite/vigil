# Running Vigil

How to run `vigil serve` as a service and point the four producers at it. Every
name, address and path here is a placeholder: `vigil.example.invalid`,
`192.0.2.10` and `lab`, `edge`, `build-example` stand for yours. The units are
examples; read them before you use them.

Install the binary first ([README](../README.md#install)), for example as
`/usr/local/bin/vigil`. Before installing it with `sudo`, check the archive in
a directory you own against the release's `SHA256SUMS`
(`sha256sum -c --ignore-missing SHA256SUMS`, or
`shasum -a 256 -c --ignore-missing SHA256SUMS` on macOS), and install only the
binary that check approved. A bundle checked after `sudo` is checked after it
may already have run.

## 1. A user and its directories

Run Vigil as its own user. It needs to read its config, its token files and the
documents it reads by file, and nothing else. It writes no files.

```console
# useradd --system --no-create-home --shell /usr/sbin/nologin vigil     # Linux
# install -d -o vigil -g vigil -m 0750 /etc/vigil
# install -d -o vigil -g vigil -m 0700 /etc/vigil/tokens
```

## 2. Token files

One secret per class and one per Cubit host, each in its own file, each
different. Vigil refuses to start when two are the same.

```console
# for name in read signal testimony cubit-lab cubit-edge; do
    (umask 077; openssl rand -hex 32 | tr -d '\n' > /etc/vigil/tokens/$name)
    chown vigil:vigil /etc/vigil/tokens/$name
    chmod 0600 /etc/vigil/tokens/$name
  done
```

| File | Who holds a copy | Opens |
| --- | --- | --- |
| `read` | readers: Facet, an agent, you | every `/v0` GET |
| `signal` | whatever sends signals | `POST /v0/signals` |
| `testimony` | the Simplex and Augur posters | their testimony routes |
| `cubit-lab`, `cubit-edge` | that one host's Cubit | `POST /v0/testimony/cubit` for that host only |

A token file must be a regular file (a symlink is refused), mode `0600` or
tighter, owned by the user that reads it, at most 4 KiB and holding a secret of
at least 32 bytes; `serve` refuses a shorter one at start. A secret manager
that exposes a secret as a symlink or as a file owned by another user is
refused at start: copy the secret into a file the service user owns. A producer
keeps its own copy under the same rules, owned by the producer's user.

## 3. The config

The usual setup is **file mode**: Vigil runs on the host where Simplex, Augur
and Scry write their documents, and reads each one with `path_ref` from the
file the producer's `--out` names. No authority token is needed. Cubit runs on
the build hosts and pushes.

```yaml
apiVersion: vigil.config/v0
listen: "127.0.0.1:10082"
authorities:
  - id: simplex
    path_ref: /var/lib/simplex/probe.json
  - id: augur
    path_ref: /var/lib/augur/verdict.json
sources:
  - id: scry
    path_ref: /var/lib/scry/status.json
  - id: cubit
    via: push
    hosts:
      - slug: lab
        token_file: /etc/vigil/tokens/cubit-lab
      - slug: edge
        token_file: /etc/vigil/tokens/cubit-edge
tokens:
  read_file: /etc/vigil/tokens/read
  signal_file: /etc/vigil/tokens/signal
```

The `vigil` user must be able to read those files.

Keep file sources on a local filesystem with timestamps of one second or finer.
`serve` decides from a file's times whether to read it again, so a network
filesystem, whose times come from another clock, or FAT and exFAT, whose times
are coarser, can leave it serving an older document.

**Optional: push mode** for an authority on another host. Its document is then
posted to the listener, guarded by the testimony token:

```yaml
apiVersion: vigil.config/v0
authorities:
  - id: simplex
    via: push
  - id: augur
    via: push
tokens:
  read_file: /etc/vigil/tokens/read
  signal_file: /etc/vigil/tokens/signal
  testimony_file: /etc/vigil/tokens/testimony
```

Save the config as `/etc/vigil/config.yaml` and check it before starting:

```console
$ vigil validate --config /etc/vigil/config.yaml
```

## 4. Where to listen

The default is loopback, and that is the right choice whenever the readers and
producers are on the same host or reach it through a tunnel.

To serve other hosts, set `listen` to **one private interface address** and add
`--allow-nonloopback` to the command:

```yaml
apiVersion: vigil.config/v0
listen: "192.0.2.10:10082"   # your private interface, never a public one
authorities:
  - id: simplex
    path_ref: /var/lib/simplex/probe.json
```

Vigil speaks plain HTTP and adds no TLS. Use a non-loopback address only on a
network that encrypts the link, such as a private overlay network or a tunnel.
Wildcard addresses are refused in every spelling.

## 5. systemd

Resident memory is steady at about 20–25 MiB with documents of ordinary size
and about 360 MiB with every document at its 4 MiB cap
([performance](performance.md)); size the host, or a `MemoryMax=`, for the
second if a producer can reach the cap.

`/etc/systemd/system/vigil.service`:

```ini
[Unit]
Description=Vigil summary listener
Documentation=https://github.com/Hedronite/vigil
After=network-online.target
Wants=network-online.target
StartLimitIntervalSec=300
StartLimitBurst=5

[Service]
Type=simple
User=vigil
Group=vigil
ExecStart=/usr/local/bin/vigil serve --config /etc/vigil/config.yaml
Restart=on-failure
RestartSec=5s

NoNewPrivileges=true
ProtectSystem=strict
ProtectHome=true
ReadOnlyPaths=-/var/lib/simplex -/var/lib/augur
PrivateTmp=true
PrivateDevices=true
IPAccounting=yes
CapabilityBoundingSet=
RestrictAddressFamilies=AF_INET AF_INET6
RestrictSUIDSGID=true
LockPersonality=true
MemoryDenyWriteExecute=true
SystemCallArchitectures=native

[Install]
WantedBy=multi-user.target
```

```console
# systemctl daemon-reload
# systemctl enable --now vigil
$ journalctl -u vigil
```

`ReadOnlyPaths=-/var/lib/simplex -/var/lib/augur` keeps the file authorities
Vigil reads readable while denying it a write, and the leading `-` lets either
path be absent on a host that pushes those documents instead.
`IPAccounting=yes` lets the unit's own counters show how much traffic the
listener carries; it changes no rule in the config.

For a non-loopback listener, append `--allow-nonloopback` to `ExecStart`.

## 6. launchd

`/Library/LaunchDaemons/invalid.example.vigil.plist`, with a `_vigil` user you
have created and token files it owns:

```xml
<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0">
<dict>
  <key>Label</key>
  <string>invalid.example.vigil</string>
  <key>ProgramArguments</key>
  <array>
    <string>/usr/local/bin/vigil</string>
    <string>serve</string>
    <string>--config</string>
    <string>/usr/local/etc/vigil/config.yaml</string>
  </array>
  <key>UserName</key>
  <string>_vigil</string>
  <key>RunAtLoad</key>
  <true/>
  <key>KeepAlive</key>
  <true/>
  <key>ThrottleInterval</key>
  <integer>10</integer>
  <key>StandardErrorPath</key>
  <string>/usr/local/var/log/vigil.log</string>
</dict>
</plist>
```

```console
# launchctl bootstrap system /Library/LaunchDaemons/invalid.example.vigil.plist
```

## 7. The producers

Only Cubit has a push client of its own.

### Simplex and Augur: a file Vigil reads

Have each write its document where Vigil's `path_ref` points (section 3):

```console
$ simplex serve --config simplex.yaml --out /var/lib/simplex/probe.json
$ augur serve --policy policy.yaml --alertmanager http://127.0.0.1:9093 --out /var/lib/augur/verdict.json
```

### Scry: a file Vigil reads

Run `scry status --out /var/lib/scry/status.json` on a timer on the Vigil host.
Scry's repository has systemd and launchd timer examples. Scry is read from a
file only; Vigil never runs it and holds no kubeconfig.

### Cubit: push

Set `host:` in `cubit.yaml` to the slug Vigil knows this host by (at most 26
characters), copy that host's token to a file Cubit's user owns, and add the
push flags. `VIGIL` is the listener's base URL, such as
`http://vigil.example.invalid:10082`.

```console
$ cubit serve --config cubit.yaml --push "$VIGIL" --token-file /etc/cubit/vigil.token
$ cubit scan  --config cubit.yaml --push "$VIGIL" --token-file /etc/cubit/vigil.token
```

`serve` pushes after every scan; `scan` pushes once and exits 8 if the push
fails. Use a Cubit release that has `--push`.

### Optional: posting a Simplex or Augur file

Neither has a push client. For an authority in push mode, a timer on its host
posts the file it writes. Keep the testimony token in a header file so it never
appears on a command line, and post more often than the freshness bound (120
seconds by default):

```console
$ (umask 077; printf 'Authorization: Bearer %s\n' "$(cat testimony.token)" > testimony.header)
$ curl -fsS --max-time 10 --noproxy '*' -H @testimony.header --data-binary @/var/lib/simplex/probe.json "$VIGIL/v0/testimony/simplex"
$ curl -fsS --max-time 10 --noproxy '*' -H @testimony.header --data-binary @/var/lib/augur/verdict.json "$VIGIL/v0/testimony/augur"
```

Success is `202` with a receipt. Posting the same document again is accepted
and changes nothing; an older one is `409 stale_testimony`.

## 8. Check it

```console
$ curl -fsS "$VIGIL/healthz"
{"status":"ok"}
$ (umask 077; printf 'Authorization: Bearer %s\n' "$(cat read.token)" > read.header)
$ curl -fsS -H @read.header "$VIGIL/v0/summary"
```

Testimony lives in memory. After a restart, a pushed source reads `unavailable`
until it pushes again.
