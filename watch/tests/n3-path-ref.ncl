# N3(c): a Vigil authority path_ref that is not the producer's out must fail.
let law = import "../law.ncl" in
let t = import "base.ncl" in

let authorities = [
  { id = "simplex", path_ref = "/var/tmp/vigil-watch/out/simplex-old.json" },
  { id = "augur", path_ref = "/var/tmp/vigil-watch/out/augur.json" },
]
in

(t.set ["vigil", "authorities"] authorities t.world) | law.Watch
