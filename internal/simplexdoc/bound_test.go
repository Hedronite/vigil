package simplexdoc_test

import (
	"runtime"
	"strconv"
	"strings"
	"testing"

	"github.com/Hedronite/vigil/internal/simplexdoc"
)

func probeBody(hosts, extra string) []byte {
	return []byte(`{"apiVersion":"simplex.probe/v0","generated_at":"2026-01-15T12:00:00Z","overall":"RED",` +
		`"vantage":{"id":"lab","status":"ok"},"hosts":[` + hosts + `]` + extra + `}`)
}

// fill repeats item, comma separated, up to size bytes.
func fill(size int, item func(i int) string) string {
	var b strings.Builder
	for i := 0; ; i++ {
		next := item(i)
		if b.Len()+len(next)+1 > size {
			return b.String()
		}
		if i > 0 {
			b.WriteByte(',')
		}
		b.WriteString(next)
	}
}

func same(item string) func(int) string { return func(int) string { return item } }

func id(i int) string { return "h" + strconv.FormatInt(int64(i), 36) }

func minimalHost(name, reasons string) string {
	return `{"id":"` + name + `","severity":"RED","reasons":[` + reasons + `]}`
}

// atTheCap are the 4 MiB bodies that cost a decoder the most, valid ones and
// refused ones.
func atTheCap() map[string]struct {
	body  []byte
	valid bool
} {
	size := simplexdoc.MaxBytes - 1024
	type shape = struct {
		body  []byte
		valid bool
	}
	one := minimalHost("lab", "")
	return map[string]shape{
		"empty hosts":      {probeBody(fill(size, same(`{}`)), ""), false},
		"null hosts":       {probeBody(fill(size, same(`null`)), ""), false},
		"repeated reasons": {probeBody(minimalHost("lab", fill(size, same(`"held"`))), ""), false},
		// The shortest elements make the longest lists.
		"empty reasons":     {probeBody(minimalHost("lab", fill(size, same(`""`))), ""), false},
		"one letter reason": {probeBody(minimalHost("lab", fill(size, same(`"a"`))), ""), false},
		"many hosts":        {probeBody(fill(size, func(i int) string { return minimalHost(id(i), "") }), ""), true},
		"many reasons":      {probeBody(minimalHost("lab", fill(size, func(i int) string { return `"` + id(i) + `"` })), ""), true},
		"unknown members":   {probeBody(one, `,"x":{`+fill(size, func(i int) string { return `"` + id(i) + `":0` })+`}`), true},
		"unknown list":      {probeBody(one, `,"checks":[`+fill(size, same(`{}`))+`]`), true},
	}
}

func allocated(fn func()) uint64 {
	var before, after runtime.MemStats
	runtime.GC()
	runtime.ReadMemStats(&before)
	fn()
	runtime.ReadMemStats(&after)
	return after.TotalAlloc - before.TotalAlloc
}

// TestDecodeAtTheCapIsBounded: whatever fills a body at the cap, decoding it
// allocates at most the budget, and a valid document is still accepted.
func TestDecodeAtTheCapIsBounded(t *testing.T) {
	for name, tc := range atTheCap() {
		t.Run(name, func(t *testing.T) {
			if n := len(tc.body); n > simplexdoc.MaxBytes || n < simplexdoc.MaxBytes-4096 {
				t.Fatalf("body is %d bytes, not at the cap", n)
			}
			var err error
			got := allocated(func() { _, err = simplexdoc.Decode(tc.body) })
			t.Logf("%d bytes allocated %.1f MiB", len(tc.body), float64(got)/(1<<20))
			if (err == nil) != tc.valid {
				t.Fatalf("valid = %v, want %v: %.200v", err == nil, tc.valid, err)
			}
			if got > allocationBudget {
				t.Errorf("allocated %d bytes, budget %d", got, allocationBudget)
			}
		})
	}
}

func BenchmarkDecodeAtTheCap(b *testing.B) {
	for name, tc := range atTheCap() {
		b.Run(strings.ReplaceAll(name, " ", "_"), func(b *testing.B) {
			b.SetBytes(int64(len(tc.body)))
			b.ReportAllocs()
			for b.Loop() {
				if _, err := simplexdoc.Decode(tc.body); (err == nil) != tc.valid {
					b.Fatal(err)
				}
			}
		})
	}
}
