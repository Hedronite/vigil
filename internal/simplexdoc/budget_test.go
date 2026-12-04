//go:build !race

package simplexdoc_test

// allocationBudget is what decoding a body at the cap may allocate in total.
const allocationBudget = 64 << 20
