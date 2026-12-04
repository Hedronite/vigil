//go:build race

package simplexdoc_test

// allocationBudget is wider under the race detector, which allocates where the
// built binary does not (a pattern match is one such place). The budget proper
// is the plain build's; this one still fails a decoder that builds a whole
// refused list.
const allocationBudget = 96 << 20
