# watch/examples/world.ncl — one complete synthetic watch.
#
# Every name is a reserved `.invalid` name and every host is one of the five
# synthetic slugs (`core`, `spoke`, `depot`, `annex`, `lab`, `edge`); nothing
# here names a real machine, seat, person or address.
#
# Every path points under `/var/tmp/vigil-watch`, a throwaway rig that exists
# only while a witness run is in flight. Cubit's `validate` reads directory
# metadata for a volume and a root, so those paths must exist on the host that
# runs the witness; `watch/README.md` says how to make them.
#
# The watch is checked by `law.Watch` before anything is exported: `nickel
# export --format json watch/examples/world.ncl` either prints the canonical
# watch or exits non-zero with every N1, N2 and N3 violation it found.
let law = import "../law.ncl" in

{
  meta = {
    name = "wave-c-synthetic",
    generated_at = "2026-12-13T00:00:00Z",
  },

  # The hosts the family knows about. A witness runs on one of them; every other
  # tool names a host only by these slugs.
  hosts = [
    { slug = "core", role = "build", address = "core.example.invalid" },
    { slug = "spoke", role = "serve", address = "spoke.example.invalid" },
    { slug = "depot", role = "serve", address = "depot.example.invalid" },
    { slug = "annex", role = "edge", address = "annex.example.invalid" },
    { slug = "lab", role = "serve", address = "lab.example.invalid" },
    { slug = "edge", role = "edge", address = "edge.example.invalid" },
  ],

  # scry: two clusters, one expected light and one dark by design.
  clusters = [
    {
      alias = "depot",
      kubeconfig = "/var/tmp/vigil-watch/kube/depot.yaml",
      expected = "light",
      timeout_s = 5,
    },
    {
      alias = "annex",
      kubeconfig = "/var/tmp/vigil-watch/kube/annex.yaml",
      expected = "dark",
      timeout_s = 10,
    },
  ],

  # Cubit's roots: one workspace root, one target directory, one cargo home.
  roots = [
    {
      alias = "checkout",
      path = "/var/tmp/vigil-watch/roots/checkout",
      mode = "workspace-root",
      max_files = 500000,
      max_duration_s = 30,
    },
    {
      alias = "build-target",
      path = "/var/tmp/vigil-watch/roots/build-target",
      mode = "target-dir",
      max_files = 200000,
    },
    {
      alias = "cargo-cache",
      path = "/var/tmp/vigil-watch/roots/cargo-cache",
      mode = "cargo-home",
    },
  ],

  # Cubit's volume probes: headroom on the work disk and a scratch mount.
  volumes = [
    { alias = "work", path = "/var/tmp/vigil-watch/volumes/work" },
    { alias = "scratch", path = "/var/tmp/vigil-watch/volumes/scratch" },
  ],

  memory = {
    enabled = true,
    top_owners = 4,
    owner_map = {
      "cargo" = "core",
      "node" = "spoke",
      "rustc" = "core",
    },
  },

  # The three file producers, and the path each writes. A Vigil path_ref must be
  # one of these three strings; N3(c) fails the export otherwise.
  producers = [
    { id = "simplex", out = "/var/tmp/vigil-watch/out/simplex.json" },
    { id = "augur", out = "/var/tmp/vigil-watch/out/augur.json" },
    { id = "scry", out = "/var/tmp/vigil-watch/out/scry.json" },
  ],

  # Endpoints, by reserved name only. The address never reaches a committed
  # config: vigil.config/v0 carries backend ids and an off-repo overlay carries
  # the address.
  backends = {
    prom = [
      { ref = "prom", address = "http://prom.example.invalid:9090", vantage = "lab" },
    ],
    alertmanager = [
      { ref = "alertmanager", address = "http://alertmanager.example.invalid:9093" },
    ],
    grafana = [
      { ref = "grafana", address = "http://grafana.example.invalid:3000" },
    ],
    vigil = [
      { ref = "vigil", address = "http://vigil.example.invalid:10082" },
    ],
  },

  # Simplex probes from the `lab` vantage. The canary needs a matching ts_reach
  # check on the named host, which `spoke` declares below.
  simplex = {
    vantage = {
      id = "lab",
      canaries = [
        { host = "spoke", port = 9100 },
      ],
    },
    hosts = [
      {
        slug = "spoke",
        checks = [
          { kind = "ts_reach", expected = "light", port = 9100 },
          { kind = "node_exporter", expected = "light", port = 9100 },
          { kind = "kube_apiserver", expected = "dark", port = 6443 },
        ],
      },
      {
        slug = "depot",
        checks = [
          { kind = "node_exporter", expected = "light", port = 9100 },
        ],
      },
      {
        slug = "edge",
        checks = [
          { kind = "prom_up", expected = "light", port = 9110, path = "/-/ready" },
        ],
      },
    ],
  },

  # Augur's policy. The default is YELLOW: GREEN is not representable.
  augur = {
    default = "YELLOW",
    watchdog = {
      alertname = "Watchdog",
      deadman_window_s = 300,
    },
    node_exporter_red_hold_s = 600,
    first_class_hosts = ["core", "spoke", "depot"],
    rules = [
      { id = "peer-prom-down", alertname = "PeerPrometheusDown", severity = "YELLOW" },
      { id = "peer-prom-absent", alertname = "PeerPrometheusAbsent", severity = "YELLOW" },
      {
        id = "node-exporter-down",
        alertname = "NodeExporterDown",
        severity = "YELLOW",
        escalate_after_s = 600,
      },
      { id = "disk-warn", alertname = "DiskSpaceWarning", severity = "YELLOW", host = "depot" },
    ],
  },

  # Cubit pushes one scan document per host; `core` is this build host.
  cubit = {
    host = "core",
    scan_interval_s = 300,
  },

  # Vigil reads the three documents and combines the two authorities. Nothing
  # in this block carries an address or a token value.
  vigil = {
    listen_host = "127.0.0.1",
    listen_port = 10082,
    freshness = {
      stale_after_s = 900,
      skew_budget_s = 10,
      declaration_grace_s = 240,
    },
    authorities = [
      { id = "simplex", path_ref = "/var/tmp/vigil-watch/out/simplex.json" },
      { id = "augur", path_ref = "/var/tmp/vigil-watch/out/augur.json" },
    ],
    sources = [
      { id = "scry", via = "file", path_ref = "/var/tmp/vigil-watch/out/scry.json" },
      {
        id = "cubit",
        via = "push",
        hosts = [
          { slug = "core", token_file = "env:VIGIL_CUBIT_TOKEN_CORE" },
        ],
      },
    ],
    queries = [
      { name = "targets_up", backend = "prom", expr = "up" },
      {
        name = "exporter_up",
        backend = "prom",
        expr = "up{job=\"node_exporter\"}",
        timeout_s = 5,
        max_series = 200,
      },
    ],
    tokens = {
      read_file = "env:VIGIL_READ_TOKEN_FILE",
      signal_file = "env:VIGIL_SIGNAL_TOKEN_FILE",
      testimony_file = "env:VIGIL_TESTIMONY_TOKEN_FILE",
    },
  },

  # Augur's holds: one announced dark with an expiry, one expected dark.
  holds = [
    {
      id = "maint-annex",
      host = "annex",
      kind = "announced_dark",
      reason = "planned_maintenance",
      expires_at = "2030-01-01T00:00:00Z",
    },
    {
      id = "kube-api-dark",
      host = "depot",
      kind = "expected_dark",
      reason = "kube_api_dark",
    },
  ],

  # One poll interval and freshness bound per source. N3(a) holds
  # stale_after_s >= 2 * interval_s for each.
  freshness = {
    simplex = { interval_s = 15, stale_after_s = 60, skew_budget_s = 10 },
    augur = { interval_s = 30, stale_after_s = 120, skew_budget_s = 10 },
    scry = { interval_s = 60, stale_after_s = 120, skew_budget_s = 10 },
    cubit = { interval_s = 300, stale_after_s = 900, skew_budget_s = 10 },
  },
} | law.Watch
