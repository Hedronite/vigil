package cubitdoc_test

import (
	"runtime"
	"strconv"
	"strings"
	"testing"

	"github.com/Hedronite/vigil/internal/cubitdoc"
)

// allocationBudget is what decoding a body at the cap may allocate in total,
// with the race detector or without.
const allocationBudget = 64 << 20

func scanBody(roots, extra string) []byte {
	return []byte(`{"apiVersion":"cubit.scan/v0","generated_at":"2026-01-15T12:00:00Z","observed":true,"host":"lab",` +
		`"roots":[` + roots + `]` + extra + `}`)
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

func boundRoot(alias, workspaces, caches, extra string) string {
	return `{"alias":"` + alias + `","mode":"workspace-root","bytes":1,"success":true,"partial":false,` +
		`"workspaces":[` + workspaces + `],"caches":[` + caches + `]` + extra + `}`
}

// fullRoots is the largest document the caps admit: every root with every
// workspace, each label as long as the body leaves room for.
func fullRoots() string {
	roots := make([]string, 0, cubitdoc.MaxRoots)
	for r := range cubitdoc.MaxRoots {
		names := make([]string, 0, cubitdoc.MaxWorkspaces)
		for w := range cubitdoc.MaxWorkspaces {
			name := strconv.Itoa(w)
			names = append(names, `{"name":"`+name+strings.Repeat("a", 33-len(name))+`","bytes":1}`)
		}
		roots = append(roots, boundRoot("r"+strconv.Itoa(r), strings.Join(names, ","), "", ""))
	}
	return strings.Join(roots, ",")
}

// atTheCap are the bodies near 4 MiB that cost a decoder the most, valid ones
// and refused ones.
func atTheCap() map[string]struct {
	body  []byte
	valid bool
} {
	size := cubitdoc.MaxBytes - 4096
	type shape = struct {
		body  []byte
		valid bool
	}
	one := boundRoot("a", "", "", "")
	members := `,"x":{` + fill(size, func(i int) string { return `"` + strconv.FormatInt(int64(i), 36) + `":0` }) + `}`
	return map[string]shape{
		"empty roots":      {scanBody(fill(size, same(`{}`)), ""), false},
		"null roots":       {scanBody(fill(size, same(`null`)), ""), false},
		"empty workspaces": {scanBody(boundRoot("a", fill(size, same(`{}`)), "", ""), ""), false},
		"many workspaces":  {scanBody(boundRoot("a", fill(size, same(`{"name":"a","bytes":1}`)), "", ""), ""), false},
		"empty caches":     {scanBody(boundRoot("a", "", fill(size, same(`{}`)), ""), ""), false},
		"every cap":        {scanBody(fullRoots(), ""), true},
		"unknown members":  {scanBody(one, members), true},
		"unknown list":     {scanBody(one, `,"x":[`+fill(size, same(`{}`))+`]`), true},
		"unread in a root": {scanBody(boundRoot("a", "", "", members), ""), true},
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

// TestDecodeAtTheCapIsBounded: whatever fills a body near the cap, decoding it
// allocates at most the budget, and a valid document is still accepted.
func TestDecodeAtTheCapIsBounded(t *testing.T) {
	for name, tc := range atTheCap() {
		t.Run(name, func(t *testing.T) {
			if n := len(tc.body); n > cubitdoc.MaxBytes || n < cubitdoc.MaxBytes*3/4 {
				t.Fatalf("body is %d bytes, not near the cap", n)
			}
			var err error
			got := allocated(func() { _, err = cubitdoc.Decode(tc.body) })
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
				if _, err := cubitdoc.Decode(tc.body); (err == nil) != tc.valid {
					b.Fatal(err)
				}
			}
		})
	}
}
