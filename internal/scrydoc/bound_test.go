package scrydoc_test

import (
	"runtime"
	"strconv"
	"strings"
	"testing"

	"github.com/Hedronite/vigil/internal/scrydoc"
)

// allocationBudget is what decoding a body at the cap may allocate in total,
// with the race detector or without.
const allocationBudget = 64 << 20

// capBytes is the file reader's cap.
const capBytes = 4 << 20

func statusBody(reasons, extra string) []byte {
	return []byte(`{"schema":"scry.status/v0","generated_at":"2026-01-15T12:00:00Z","cluster":{"alias":"lab"},` +
		`"observed":true,"severity":"RED","reasons":[` + reasons + `]` + extra + `}`)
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

// atTheCap are the 4 MiB bodies that cost a decoder the most, valid ones and
// refused ones.
func atTheCap() map[string]struct {
	body  []byte
	valid bool
} {
	size := capBytes - 1024
	type shape = struct {
		body  []byte
		valid bool
	}
	members := fill(size, func(i int) string { return `"` + strconv.FormatInt(int64(i), 36) + `":0` })
	return map[string]shape{
		"repeated reasons": {statusBody(fill(size, same(`"internal"`)), ""), false},
		"null reasons":     {statusBody(fill(size, same(`null`)), ""), false},
		"unknown members":  {statusBody("", `,"x":{`+members+`}`), true},
		"unknown list":     {statusBody("", `,"x":[`+fill(size, same(`{}`))+`]`), true},
		"unread in nodes":  {statusBody("", `,"nodes":{"total":1,"ready":1,"x":{`+members+`}}`), true},
		"unread in readyz": {statusBody("", `,"readyz":{"ok":true,"x":{`+members+`}}`), true},
		"node items":       {statusBody("", `,"nodes":{"total":1,"ready":1,"items":[`+fill(size, same(`{}`))+`]}`), true},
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
			if n := len(tc.body); n > capBytes || n < capBytes-4096 {
				t.Fatalf("body is %d bytes, not at the cap", n)
			}
			var err error
			got := allocated(func() { _, err = scrydoc.Decode(tc.body) })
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
				if _, err := scrydoc.Decode(tc.body); (err == nil) != tc.valid {
					b.Fatal(err)
				}
			}
		})
	}
}
