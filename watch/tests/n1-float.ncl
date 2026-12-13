# N1: a fractional duration must fail `nickel export` before anything is written.
#
# N3(a) still holds (60 >= 2 * 22.5), so the only rule that can fail is the
# whole-number rule on the interval.
let law = import "../law.ncl" in
let t = import "base.ncl" in

(t.set ["freshness", "simplex", "interval_s"] 22.5 t.world) | law.Watch
