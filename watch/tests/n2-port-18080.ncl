# N2: Simplex's denied port 18080 must fail `nickel export`.
#
# The canary and the check that answers it both move to 18080, so the only rule
# that can fail is the denied-port rule and not canary reachability.
let law = import "../law.ncl" in
let t = import "base.ncl" in

let canaries = [{ host = "spoke", port = 18080 }] in
let hosts =
  t.world.simplex.hosts
  |> std.array.map (fun h =>
    if h.slug == "spoke" then
      std.record.update
        "checks"
        (
          h.checks
          |> std.array.map (fun c =>
            if c.kind == "ts_reach" then std.record.update "port" 18080 c else c
          )
        )
        h
    else
      h
  )
in

(
  t.set
    ["simplex", "vantage", "canaries"]
    canaries
    (t.set ["simplex", "hosts"] hosts t.world)
) | law.Watch
