package augurdoc_test

import (
	"runtime"
	"strconv"
	"strings"
	"testing"

	"github.com/Hedronite/vigil/internal/augurdoc"
)

// shell is a document whose lists the shapes below fill.
type shell struct {
	reasons, sources, alerts, extra string
}

func (s shell) body() []byte {
	return []byte(`{"apiVersion":"augur.verdict/v0","generated_at":"2026-01-15T12:00:00Z","time_source":"wall",` +
		`"overall":"RED","policy_sha256":"` + strings.Repeat("a", 64) + `","watchdog":{"seen":true,"last_seen":null},` +
		`"reasons":[` + s.reasons + `],"sources":[` + s.sources + `],"alerts":[` + s.alerts + `]` + s.extra + `}`)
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

func slug(i int) string { return `"` + strconv.FormatInt(int64(i), 36) + `"` }

const minimalSource = `{"id":"a","state":"ok","last_ok":null,"alert_count":0}`

func minimalAlert(replicas string) string {
	return `{"name":"a","host":"a","severity":"RED","source_severity":null,"expected":false,"status":"active",` +
		`"starts_at":"2026-01-15T12:00:00Z","replicas":[` + replicas + `],"rule_id":null,"reasons":[]}`
}

func alertWithReasons(reasons string) string {
	return strings.Replace(minimalAlert(""), `"reasons":[]`, `"reasons":[`+reasons+`]`, 1)
}

// atTheCap are the 4 MiB bodies that cost a decoder the most, valid ones and
// refused ones.
func atTheCap() map[string]struct {
	body  []byte
	valid bool
} {
	size := augurdoc.MaxBytes - 1024
	type shape = struct {
		body  []byte
		valid bool
	}
	return map[string]shape{
		"empty alerts":     {shell{alerts: fill(size, same(`{}`))}.body(), false},
		"null alerts":      {shell{alerts: fill(size, same(`null`))}.body(), false},
		"empty sources":    {shell{sources: fill(size, same(`{}`))}.body(), false},
		"repeated reasons": {shell{reasons: fill(size, same(`"heartbeat"`))}.body(), false},
		// The shortest elements make the longest lists.
		"empty reasons":      {shell{reasons: fill(size, same(`""`))}.body(), false},
		"one letter reason":  {shell{reasons: fill(size, same(`"a"`))}.body(), false},
		"empty replicas":     {shell{alerts: minimalAlert(fill(size, same(`""`)))}.body(), false},
		"one letter replica": {shell{alerts: minimalAlert(fill(size, same(`"a"`)))}.body(), false},
		"empty alert codes":  {shell{alerts: alertWithReasons(fill(size, same(`""`)))}.body(), false},
		"many alerts":        {shell{alerts: fill(size, same(minimalAlert("")))}.body(), true},
		"many sources":       {shell{sources: fill(size, same(minimalSource))}.body(), true},
		"many replicas":      {shell{alerts: minimalAlert(fill(size, slug))}.body(), true},
		"unknown members": {shell{extra: `,"x":{` + fill(size, func(i int) string {
			return slug(i) + `:0`
		}) + `}`}.body(), true},
		"unknown list": {shell{extra: `,"x":[` + fill(size, same(`{}`)) + `]`}.body(), true},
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
			if n := len(tc.body); n > augurdoc.MaxBytes || n < augurdoc.MaxBytes-4096 {
				t.Fatalf("body is %d bytes, not at the cap", n)
			}
			var err error
			got := allocated(func() { _, err = augurdoc.Decode(tc.body) })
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
				if _, err := augurdoc.Decode(tc.body); (err == nil) != tc.valid {
					b.Fatal(err)
				}
			}
		})
	}
}
