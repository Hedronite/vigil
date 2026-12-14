# N3(e): a Cubit push host slug longer than 26 characters must fail.
#
# The 27-character slug is added to hosts[] as well, so the only rule it breaks
# is the 26-character push-host bound, not referential integrity.
let law = import "../law.ncl" in
let t = import "base.ncl" in
let long = "core-build-host-very-long-x" in

let hosts = t.world.hosts @ [{ slug = long, role = "build", address = "core.example.invalid" }] in

(t.set ["cubit", "host"] long (t.set ["hosts"] hosts t.world)) | law.Watch
