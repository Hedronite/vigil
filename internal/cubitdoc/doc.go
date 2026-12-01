// Package cubitdoc reads the document Cubit pushes, cubit.scan/v0, and
// projects it into the cubit{} block.
//
// The document arrives by push (POST /v0/testimony/cubit), so there is no file
// reader here: the route decodes the body it already bounded. Cubit is not an
// authority, so nothing here carries a colour into overall: the block is disk
// data only, and every path, cap, duration, skip count, error reason and the
// freshness header stay out of it.
//
// The reader has the same shape as the ones for Simplex, Augur and Scry: the
// contract's members are read by exact name, once, and a document this build
// cannot use is refused whole with one of two detail codes rather than read in
// part.
package cubitdoc
