# N3(d): an announced dark whose expiry is not RFC 3339 UTC must fail.
#
# The offset form is a legal RFC 3339 timestamp but not a UTC one, so this proves
# the `Z` in the Timestamp contract is enforced and not only the shape.
let law = import "../law.ncl" in
let t = import "base.ncl" in

let holds =
  t.world.holds
  |> std.array.map (fun h =>
    if h.id == "maint-annex" then
      std.record.update "expires_at" "2030-01-01T00:00:00+02:00" h
    else
      h
  )
in

(t.set ["holds"] holds t.world) | law.Watch
