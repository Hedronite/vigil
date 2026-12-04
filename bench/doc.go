// Package bench holds the measurements behind docs/performance.md: the readers
// at their cap, the combiner with every producer, and the built binary run
// once and served over loopback.
//
// The benchmarks run with:
//
//	go test -run '^$' -bench . -benchmem ./bench
//
// The binary measurements build and run the program, so they are skipped unless
// asked for:
//
//	VIGIL_PERF=1 go test -count=1 -v -run Budget ./bench
package bench
