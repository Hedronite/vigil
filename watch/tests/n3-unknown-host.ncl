# N3(b): a hold on a host that hosts[] does not name must fail `nickel export`.
let law = import "../law.ncl" in
let t = import "base.ncl" in

let holds =
  t.world.holds
  @ [
    {
      id = "unknown-host-hold",
      host = "ghost",
      kind = "expected_dark",
      reason = "unknown_host",
    },
  ]
in

(t.set ["holds"] holds t.world) | law.Watch
