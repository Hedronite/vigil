# N3(a): stale_after_s < 2 * interval_s must fail `nickel export`.
let law = import "../law.ncl" in
let t = import "base.ncl" in

(t.set ["freshness", "simplex", "stale_after_s"] 20 t.world) | law.Watch
