# watch/law.ncl — the shared vocabulary and the `Watch` contract.
#
# A *watch* is one declaration of everything the five binaries are configured
# with: which hosts exist, which clusters to expect light or dark, Cubit's
# roots, volumes and memory collector, the Prometheus, Alertmanager, Grafana and
# Vigil endpoints, Augur's holds, and the freshness budget of every source.
#
# `nickel export --format json` evaluates these contracts. A world that breaks
# N1 (a float where whole seconds are required), N2 (a malformed slug, port,
# path or timestamp) or N3 (a cross-tool reference that does not line up) fails
# before `watch/emit.nu` can create or write a single output file.
#
# Usage, from a world file that sits beside this one:
#
#   let law = import "../law.ncl" in
#   { ... } | law.Watch
#
# Every contract here is closed: an unknown field is an error, so a typo cannot
# silently drop a host, a hold or a root.
#
# Vocabulary follows the five config contracts:
#   Slug         simplex.config/v0 host ids, cubit.config/v0 root aliases, vigil.config/v0 ids
#   HostSlug26   the Cubit push host: a drift witness is `cubit-` plus the host and a
#                summary subject slug is 32 characters, so the host is at most 26
#   ClusterAlias scry.config/v0 [[cluster]] alias
#   Timestamp    RFC 3339 UTC, the only form a hold expiry or a watch stamp takes
#   Locator      vigil.config/v0 path_ref and token_file: `env:NAME` or an absolute path
#
# N1, zero floats. Every duration, count, port and threshold is a whole number:
# `PosInt` and `NonNegInt` refuse a fraction outright. Nickel has one number
# type, so a literal such as `2.0` normalises to `2` and exports as an integer;
# a fractional literal such as `2.5` is refused.
let ok = fun value => 'Ok value in

let bad = fun msg => 'Error { message = msg } in

# where message predicate: a contract that reports `message` when `predicate`
# is false.
let where = fun message predicate =>
  std.contract.custom (fun label value => if predicate value then ok value else bad message)
in

# str_where message regex: a string matching an anchored regex.
let str_where = fun message regex =>
  where message (fun v => std.is_string v && std.string.is_match regex v)
in

let is_int = fun v => std.is_number v && std.number.is_integer v in

# int_where message low high: a whole number in [low, high].
let int_where = fun message low high =>
  where message (fun v => is_int v && v >= low && v <= high)
in

# no_dot value: false when a path carries a `.` or `..` component, which every
# producer expands and refuses.
let no_dot = fun v => !(std.string.is_match "(^|/)\\.\\.?(/|$)" v) in

let is_abs_path = fun v =>
  std.is_string v && std.string.is_match "^/[A-Za-z0-9._/-]{1,255}$" v && no_dot v
in

let CSlug =
  str_where
    "expected a slug: ^[a-z][a-z0-9-]{0,31}$"
    "^[a-z][a-z0-9-]{0,31}$"
in

let CHostSlug26 =
  str_where
    "expected a Cubit push host slug of at most 26 characters: ^[a-z][a-z0-9-]{0,25}$"
    "^[a-z][a-z0-9-]{0,25}$"
in

let CClusterAlias =
  str_where
    "expected a scry cluster alias: ^[a-z0-9][a-z0-9-]{0,31}$"
    "^[a-z0-9][a-z0-9-]{0,31}$"
in

let CSeverity =
  str_where
    "expected GREEN, YELLOW or RED"
    "^(GREEN|YELLOW|RED)$"
in

let CAugurDefault =
  str_where
    "expected YELLOW or RED: GREEN is not representable as an Augur default"
    "^(YELLOW|RED)$"
in

let CAugurSeverity =
  str_where
    "expected YELLOW or RED: a rule can only raise a severity"
    "^(YELLOW|RED)$"
in

let CReason =
  str_where
    "expected a reason token: ^[a-z][a-z0-9_]{0,47}$"
    "^[a-z][a-z0-9_]{0,47}$"
in

let CTimestamp =
  str_where
    "expected an RFC 3339 UTC timestamp, for example 2026-01-01T00:00:00Z"
    "^[0-9]{4}-[0-9]{2}-[0-9]{2}T[0-9]{2}:[0-9]{2}:[0-9]{2}(\\.[0-9]{1,9})?Z$"
in

let CPosInt =
  where
    "expected a whole number greater than zero (durations are integer seconds)"
    (fun v => is_int v && v > 0)
in

let CNonNegInt =
  where
    "expected a whole number of zero or more (no fractions)"
    (fun v => is_int v && v >= 0)
in

# WatchPort: a TCP port any tool may name. 18080 is Simplex's denied port and is
# refused everywhere in the watch, so no config can slip it in through a canary
# or a listener.
let CWatchPort =
  where
    "expected a port in 1-65535; 18080 is Simplex's denied port"
    (fun v => is_int v && v >= 1 && v <= 65535 && v != 18080)
in

# AbsPath: the absolute-path form vigil.config/v0 accepts for a path_ref or a
# token_file, and scry.config/v0 accepts for a kubeconfig.
let CAbsPath =
  where
    "expected an absolute path of / plus [A-Za-z0-9._/-], with no . or .. component"
    is_abs_path
in

# Locator: an environment indirection or an absolute path. Never a URL, never a
# relative path.
let CLocator =
  where
    "expected env:NAME or an absolute path (a vigil.config/v0 locator)"
    (fun v => std.is_string v && (std.string.is_match "^env:[A-Z][A-Z0-9_]{1,63}$" v || is_abs_path v))
in

# CubitPath: absolute or `~/...`, as cubit.config/v0 spells a root or a volume.
let CCubitPath =
  where
    "expected an absolute path or a ~/... path for a Cubit root or volume"
    (fun v =>
      std.is_string v
      && std.string.is_match "^(/|~/)[A-Za-z0-9._/-]{1,255}$" v
      && no_dot v
    )
in

# InvalidAddress and InvalidURL keep every name in the reserved `.invalid`
# space, so a world can never name a real machine or reach a real address.
let CInvalidAddress =
  str_where
    "expected a reserved name under .invalid, for example core.example.invalid"
    "^[a-z][a-z0-9-]*(\\.[a-z0-9-]+)*\\.invalid$"
in

let CInvalidURL =
  str_where
    "expected an http URL on a reserved .invalid name, with no userinfo"
    "^http://[a-z][a-z0-9-]*(\\.[a-z0-9-]+)*\\.invalid(:[0-9]{1,5})?$"
in

let CId63 =
  str_where
    "expected an id: ^[a-z0-9][a-z0-9-]{0,63}$"
    "^[a-z0-9][a-z0-9-]{0,63}$"
in

let CCubitSlug =
  str_where
    "expected a Cubit slug: ^[a-z0-9][a-z0-9._-]{0,63}$"
    "^[a-z0-9][a-z0-9._-]{0,63}$"
in

let CQueryName =
  str_where
    "expected a query name: ^[a-z][a-z0-9_]{0,63}$"
    "^[a-z][a-z0-9_]{0,63}$"
in

let CNonEmptyStr =
  where
    "expected a non-empty string"
    (fun v => std.is_string v && std.string.length v > 0)
in

let CRole = str_where "expected build, serve or edge" "^(build|serve|edge)$" in
let CExpected = str_where "expected light or dark" "^(light|dark)$" in
let CRootMode =
  str_where
    "expected one of cubit.config/v0's root modes"
    "^(workspace-root|target-dir|cargo-home|sccache|go-mod-cache|bun-cache|npm-cache)$"
in
let CCheckKind =
  str_where
    "expected one of simplex.config/v0's check kinds"
    "^(ts_reach|lan_reach|node_exporter|prom_up|kube_apiserver|ssh)$"
in
let CPromPath =
  str_where
    "expected /metrics, /-/ready or /-/healthy"
    "^(/metrics|/-/ready|/-/healthy)$"
in
let CHoldKind =
  str_where
    "expected expected_dark, known_hold or announced_dark"
    "^(expected_dark|known_hold|announced_dark)$"
in
let CVia = str_where "expected file or push" "^(file|push)$" in
let CProducerId = str_where "expected augur, scry or simplex" "^(augur|scry|simplex)$" in
let CAuthorityId = str_where "expected augur or simplex" "^(augur|simplex)$" in
let CSourceId = str_where "expected scry or cubit" "^(scry|cubit)$" in
let CListenHost =
  str_where
    "expected the loopback literal 127.0.0.1 or a bracketed ::1"
    "^(127\\.0\\.0\\.1|\\[::1\\])$"
in

let CMeta = {
  name | CSlug,
  generated_at | CTimestamp,
}
in

let CHost = {
  slug | CSlug,
  role | CRole,
  address | CInvalidAddress,
}
in

let CCluster = {
  alias | CClusterAlias,
  kubeconfig | CAbsPath,
  expected | CExpected,
  timeout_s | int_where "expected a whole number of seconds in 1-60" 1 60,
}
in

let CRoot = {
  alias | CSlug,
  path | CCubitPath,
  mode | CRootMode,
  max_files | int_where "expected a whole number of files in 1000-100000000" 1000 100000000 | optional,
  max_duration_s | CPosInt | optional,
}
in

let CVolume = {
  alias | CSlug,
  path | CCubitPath,
}
in

let CMemory = {
  enabled | Bool,
  top_owners | int_where "expected a whole number of owners in 0-16" 0 16,
  owner_map | { _ | CCubitSlug } | optional,
}
in

let CProducer = {
  id | CProducerId,
  out | CAbsPath,
}
in

let CPromEndpoint = {
  ref | CSlug,
  address | CInvalidURL,
  vantage | CSlug,
}
in

let CEndpoint = {
  ref | CSlug,
  address | CInvalidURL,
}
in

let CBackends = {
  prom | Array CPromEndpoint,
  alertmanager | Array CEndpoint,
  grafana | Array CEndpoint,
  vigil | Array CEndpoint,
}
in

let CCanary = {
  host | CSlug,
  port | CWatchPort,
}
in

let CCheckShape = {
  kind | CCheckKind,
  expected | CExpected,
  port | CWatchPort | optional,
  path | CPromPath | optional,
}
in

# Check: a path is legal only on a prom_up check, as simplex.config/v0 states.
let CCheck =
  std.contract.custom (fun label value =>
    let c = value | CCheckShape in
    if c.kind != "prom_up" && std.record.has_field "path" c then
      bad "a path is legal only on a prom_up check"
    else
      ok c
  )
in

let CSimplexHost = {
  slug | CSlug,
  checks | std.array.NonEmpty | Array CCheck,
}
in

let CSimplex = {
  vantage
    | {
      id | CSlug,
      canaries | Array CCanary,
    },
  hosts | Array CSimplexHost,
}
in

let CRuleShape = {
  id | CId63,
  alertname | CNonEmptyStr,
  severity | CAugurSeverity,
  host | CSlug | optional,
  escalate_after_s | CPosInt | optional,
}
in

# Rule: only a YELLOW rule may escalate, and it escalates to RED.
let CRule =
  std.contract.custom (fun label value =>
    let r = value | CRuleShape in
    if r.severity == "RED" && std.record.has_field "escalate_after_s" r then
      bad "a RED rule is already worst; escalate_after_s belongs on a YELLOW rule"
    else
      ok r
  )
in

let CAugur = {
  default | CAugurDefault,
  watchdog
    | {
      alertname | CNonEmptyStr,
      deadman_window_s | CPosInt,
    },
  node_exporter_red_hold_s | CPosInt,
  first_class_hosts | Array CSlug,
  rules | Array CRule,
}
in

let CCubit = {
  host | CHostSlug26,
  scan_interval_s | int_where "expected cubit scan.interval in 30-86400 whole seconds" 30 86400,
}
in

let CAuthority = {
  id | CAuthorityId,
  path_ref | CLocator,
}
in

let CPushHost = {
  slug | CHostSlug26,
  token_file | CLocator,
}
in

let CSourceShape = {
  id | CSourceId,
  via | CVia,
  path_ref | CLocator | optional,
  hosts | Array CPushHost | optional,
}
in

# Source: the transport decides the shape. A scry source is read from a file and
# takes no hosts; a pushed Cubit source takes hosts and no path_ref.
let CSource =
  std.contract.custom (fun label value =>
    let s = value | CSourceShape in
    if s.id == "scry" then
      if s.via != "file" then
        bad "a scry source is read from a file: via must be file"
      else if !(std.record.has_field "path_ref" s) then
        bad "a scry source needs path_ref"
      else if std.record.has_field "hosts" s then
        bad "a scry source takes no hosts"
      else
        ok s
    else if s.via == "push" then
      if std.record.has_field "path_ref" s then
        bad "a pushed Cubit source forbids path_ref"
      else if !(std.record.has_field "hosts" s) then
        bad "a pushed Cubit source needs hosts"
      else
        ok s
    else if !(std.record.has_field "path_ref" s) then
      bad "a file Cubit source needs path_ref"
    else
      ok s
  )
in

let CQuery = {
  name | CQueryName,
  backend | CSlug,
  expr | CNonEmptyStr,
  timeout_s | int_where "expected a whole number of seconds in 1-10" 1 10 | optional,
  max_series | int_where "expected a whole number of series in 1-200" 1 200 | optional,
}
in

let CVigilFreshness = {
  stale_after_s | int_where "expected vigil freshness.stale_after in 1-9999 whole seconds" 1 9999,
  skew_budget_s | int_where "expected vigil freshness.skew_budget in 1-300 whole seconds" 1 300,
  declaration_grace_s | int_where "expected declaration_grace_s in 0-86400" 0 86400,
}
in

let CVigil = {
  listen_host | CListenHost,
  listen_port | CWatchPort,
  freshness | CVigilFreshness,
  authorities | std.array.NonEmpty | Array CAuthority,
  sources | Array CSource,
  queries | Array CQuery,
  tokens
    | {
      read_file | CLocator,
      signal_file | CLocator,
      testimony_file | CLocator,
    },
}
in

let CHoldShape = {
  id | CId63,
  host | CSlug,
  kind | CHoldKind,
  reason | CReason,
  expires_at | CTimestamp | optional,
}
in

# Hold: an announced dark carries an RFC 3339 UTC expiry; Augur forbids an expiry
# on the other two kinds, so the contract requires it there and refuses it here.
let CHold =
  std.contract.custom (fun label value =>
    let h = value | CHoldShape in
    if h.kind == "announced_dark" && !(std.record.has_field "expires_at" h) then
      bad "an announced_dark hold needs expires_at as an RFC 3339 UTC timestamp"
    else if h.kind != "announced_dark" && std.record.has_field "expires_at" h then
      bad "only an announced_dark hold takes expires_at; Augur forbids it on another kind"
    else
      ok h
  )
in

let CFresh = {
  interval_s | CPosInt,
  stale_after_s | CPosInt,
  skew_budget_s | int_where "expected a whole number of seconds in 1-300" 1 300,
}
in

let CFreshness = {
  simplex | CFresh,
  augur | CFresh,
  scry | CFresh,
  cubit | CFresh,
}
in

# WatchShape: the closed structure. Every field must be present.
let CWatchShape = {
  meta | CMeta,
  hosts | std.array.NonEmpty | Array CHost,
  clusters | Array CCluster,
  roots | std.array.NonEmpty | Array CRoot,
  volumes | Array CVolume,
  memory | CMemory,
  producers | Array CProducer,
  backends | CBackends,
  simplex | CSimplex,
  augur | CAugur,
  cubit | CCubit,
  vigil | CVigil,
  holds | Array CHold,
  freshness | CFreshness,
}
in

let unique = fun xs =>
  let sorted = std.array.sort std.string.compare xs in
  std.array.length sorted == std.array.length (std.array.dedup_sorted std.string.compare sorted)
in

let source_names = ["simplex", "augur", "scry", "cubit"] in

# Watch: the structure plus the N3 cross-tool invariants. Every violation is
# collected, so one export names all of them at once.
let CWatch =
  std.contract.custom (fun label value =>
    let v = value | CWatchShape in

    let host_slugs = std.array.map (fun h => h.slug) v.hosts in
    let known_host = fun s => std.array.elem s host_slugs in

    let producer = fun id =>
      std.array.at_or
        0
        { id = "missing", out = "" }
        (std.array.filter (fun p => p.id == id) v.producers)
    in
    let producer_out = fun id => (producer id).out in

    let root_paths = std.array.map (fun r => r.path) v.roots in
    let volume_paths = std.array.map (fun vol => vol.path) v.volumes in
    let prom_refs = std.array.map (fun p => p.ref) v.backends.prom in
    let grafana_refs = std.array.map (fun g => g.ref) v.backends.grafana in

    let canary_ok = fun c =>
      std.array.any
        (fun h =>
          h.slug == c.host
          && std.array.any
            (fun chk => chk.kind == "ts_reach" && std.record.get_or "port" 0 chk == c.port)
            h.checks
        )
        v.simplex.hosts
    in

    let fresh = fun name => std.record.get name v.freshness in
    let stale_of = fun name => (fresh name).stale_after_s in

    # N2: uniqueness inside each declared namespace.
    let e_hosts_unique =
      if unique host_slugs then [] else ["hosts[].slug must be unique"]
    in
    let e_clusters_unique =
      if unique (std.array.map (fun c => c.alias) v.clusters) then
        []
      else
        ["clusters[].alias must be unique"]
    in
    let e_roots_unique =
      if unique (std.array.map (fun r => r.alias) v.roots) then
        []
      else
        ["roots[].alias must be unique"]
    in
    let e_root_paths_unique =
      if unique root_paths then [] else ["roots[].path must be unique"]
    in
    let e_volumes_unique =
      if unique (std.array.map (fun vol => vol.alias) v.volumes) then
        []
      else
        ["volumes[].alias must be unique"]
    in
    let e_volume_paths_unique =
      if unique volume_paths then [] else ["volumes[].path must be unique"]
    in
    let e_backends_unique =
      if unique (prom_refs @ grafana_refs) then
        []
      else
        ["backends[].ref must be unique across prom and grafana"]
    in

    # N3(c): the producer set is exactly the three file producers, once each.
    let e_producers =
      if std.array.length v.producers == 3
      && unique (std.array.map (fun p => p.id) v.producers) then
        []
      else
        ["producers[] must declare exactly augur, scry and simplex once each"]
    in
    let e_producers_complete =
      if std.array.all
        (fun id => std.array.any (fun p => p.id == id) v.producers)
        ["augur", "scry", "simplex"] then
        []
      else
        ["producers[] must hold the augur, scry and simplex output paths"]
    in

    # N3(b): every host a tool names exists in hosts[].
    let e_simplex_hosts =
      std.array.filter (fun h => !(known_host h.slug)) v.simplex.hosts
      |> std.array.map (fun h => "simplex host '%{h.slug}' is not in hosts[]")
    in
    let e_simplex_vantage =
      if known_host v.simplex.vantage.id then
        []
      else
        ["simplex vantage '%{v.simplex.vantage.id}' is not in hosts[]"]
    in
    let e_canaries =
      std.array.filter (fun c => !(canary_ok c)) v.simplex.vantage.canaries
      |> std.array.map (fun c => "simplex canary '%{c.host}:%{std.string.from_number c.port}' has no ts_reach check answering it")
    in
    let e_augur_first_class =
      std.array.filter (fun s => !(known_host s)) v.augur.first_class_hosts
      |> std.array.map (fun s => "augur first_class_hosts '%{s}' is not in hosts[]")
    in
    let e_augur_rules =
      std.array.filter
        (fun r => std.record.has_field "host" r && !(known_host r.host))
        v.augur.rules
      |> std.array.map (fun r => "augur rule '%{r.id}' names a host that is not in hosts[]")
    in
    let e_cubit_host =
      if known_host v.cubit.host then
        []
      else
        ["cubit.host '%{v.cubit.host}' is not in hosts[]"]
    in
    let e_cubit_roots =
      std.array.filter
        (fun r => std.record.get_or "max_duration_s" 0 r >= v.cubit.scan_interval_s)
        v.roots
      |> std.array.map (fun r => "roots[] '%{r.alias}' max_duration_s must be under cubit.scan_interval_s")
    in
    let e_hold_hosts =
      std.array.filter (fun h => !(known_host h.host)) v.holds
      |> std.array.map (fun h => "hold '%{h.id}' names host '%{h.host}' which is not in hosts[]")
    in
    let e_hold_ids =
      if unique (std.array.map (fun h => h.id) v.holds) then
        []
      else
        ["holds[].id must be unique"]
    in
    let e_cubit_push =
      std.array.filter (fun s => s.id == "cubit") v.vigil.sources
      |> std.array.map (fun s =>
        std.array.filter
          (fun h => !(known_host h.slug))
          (std.record.get_or "hosts" [] s)
        |> std.array.map (fun h => "vigil cubit push host '%{h.slug}' is not in hosts[]")
      )
      |> std.array.flatten
    in

    # N3(c): a Vigil path_ref is the path its producer writes.
    let e_authorities =
      std.array.map
        (fun a =>
          if a.path_ref == producer_out a.id then
            []
          else
            ["vigil authority '%{a.id}' path_ref must equal producers[] '%{a.id}' out"]
        )
        v.vigil.authorities
      |> std.array.flatten
    in
    let e_authority_ids =
      if unique (std.array.map (fun a => a.id) v.vigil.authorities) then
        []
      else
        ["vigil authorities[].id must be unique"]
    in
    let e_source_ids =
      if unique (std.array.map (fun s => s.id) v.vigil.sources) then
        []
      else
        ["vigil sources[].id must be unique"]
    in
    let e_scry_path =
      std.array.filter (fun s => s.id == "scry") v.vigil.sources
      |> std.array.map (fun s =>
        if std.record.get_or "path_ref" "" s == producer_out "scry" then
          []
        else
          ["vigil source 'scry' path_ref must equal producers[] 'scry' out"]
      )
      |> std.array.flatten
    in
    let e_query_backends =
      std.array.filter (fun q => !(std.array.elem q.backend prom_refs)) v.vigil.queries
      |> std.array.map (fun q => "query '%{q.name}' names backend '%{q.backend}', which is not a prom backend")
    in

    # N3(a): a document is stale only after two whole poll intervals.
    let e_freshness =
      std.array.map
        (fun name =>
          let f = fresh name in
          if f.stale_after_s >= 2 * f.interval_s then
            []
          else
            ["freshness.%{name}.stale_after_s must be at least 2 * interval_s"]
        )
        source_names
      |> std.array.flatten
    in
    let max_stale = std.array.fold_left std.number.max 0 (std.array.map stale_of source_names) in
    let max_skew =
      std.array.fold_left
        std.number.max
        0
        (std.array.map (fun name => (fresh name).skew_budget_s) source_names)
    in
    let e_global_stale =
      if v.vigil.freshness.stale_after_s >= max_stale then
        []
      else
        ["vigil.freshness.stale_after_s must cover every source's stale_after_s"]
    in
    let e_global_skew =
      if v.vigil.freshness.skew_budget_s >= max_skew then
        []
      else
        ["vigil.freshness.skew_budget_s must cover every source's skew_budget_s"]
    in

    let errors =
      e_hosts_unique
      @ e_clusters_unique
      @ e_roots_unique
      @ e_root_paths_unique
      @ e_volumes_unique
      @ e_volume_paths_unique
      @ e_backends_unique
      @ e_producers
      @ e_producers_complete
      @ e_simplex_hosts
      @ e_simplex_vantage
      @ e_canaries
      @ e_augur_first_class
      @ e_augur_rules
      @ e_cubit_host
      @ e_cubit_roots
      @ e_hold_hosts
      @ e_hold_ids
      @ e_cubit_push
      @ e_authorities
      @ e_authority_ids
      @ e_source_ids
      @ e_scry_path
      @ e_query_backends
      @ e_freshness
      @ e_global_stale
      @ e_global_skew
    in

    if std.array.length errors == 0 then
      ok v
    else
      bad (std.string.join "; " errors)
  )
in

{
  Slug = CSlug,
  HostSlug26 = CHostSlug26,
  ClusterAlias = CClusterAlias,
  Severity = CSeverity,
  AugurDefault = CAugurDefault,
  AugurSeverity = CAugurSeverity,
  Reason = CReason,
  Timestamp = CTimestamp,
  PosInt = CPosInt,
  NonNegInt = CNonNegInt,
  WatchPort = CWatchPort,
  AbsPath = CAbsPath,
  Locator = CLocator,
  CubitPath = CCubitPath,
  InvalidAddress = CInvalidAddress,
  InvalidURL = CInvalidURL,
  Id63 = CId63,
  CubitSlug = CCubitSlug,
  QueryName = CQueryName,
  NonEmptyStr = CNonEmptyStr,
  Role = CRole,
  Expected = CExpected,
  RootMode = CRootMode,
  CheckKind = CCheckKind,
  PromPath = CPromPath,
  HoldKind = CHoldKind,
  Via = CVia,
  ProducerId = CProducerId,
  AuthorityId = CAuthorityId,
  SourceId = CSourceId,
  ListenHost = CListenHost,
  Meta = CMeta,
  Host = CHost,
  Cluster = CCluster,
  Root = CRoot,
  Volume = CVolume,
  Memory = CMemory,
  Producer = CProducer,
  PromEndpoint = CPromEndpoint,
  Endpoint = CEndpoint,
  Backends = CBackends,
  Canary = CCanary,
  CheckShape = CCheckShape,
  Check = CCheck,
  SimplexHost = CSimplexHost,
  Simplex = CSimplex,
  RuleShape = CRuleShape,
  Rule = CRule,
  Augur = CAugur,
  Cubit = CCubit,
  Authority = CAuthority,
  PushHost = CPushHost,
  SourceShape = CSourceShape,
  Source = CSource,
  Query = CQuery,
  VigilFreshness = CVigilFreshness,
  Vigil = CVigil,
  HoldShape = CHoldShape,
  Hold = CHold,
  Fresh = CFresh,
  Freshness = CFreshness,
  WatchShape = CWatchShape,
  Watch = CWatch,
}
