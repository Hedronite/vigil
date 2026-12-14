# watch/tests/base.ncl — the example world as plain data, plus one `set` helper.
#
# A file that applies a contract keeps that contract on every field, and Nickel's
# merge `&` refuses two different values in one place. A fixture therefore needs
# both a contracted-free copy of the world and a way to replace one leaf, so that
# the rule it breaks is the rule under test and not the merge itself.
#
# One JSON round trip drops the contracts and keeps the data.
let plain = fun v => std.deserialize 'Json (std.serialize 'Json v) in

# set path value record: replace the leaf `path` (an array of field names).
let rec setter = fun path value target =>
  if std.array.length path == 0 then
    value
  else
    let key = std.array.first path in
    std.record.update
      key
      (setter (std.array.drop_first path) value (std.record.get key target))
      target
in

{
  world = plain (import "../examples/world.ncl"),
  set = setter,
}
