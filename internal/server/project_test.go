package server

import (
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"testing"
	"time"

	"github.com/Hedronite/vigil/internal/augurdoc"
	"github.com/Hedronite/vigil/internal/simplexdoc"
	"github.com/Hedronite/vigil/internal/summary"
)

const bound = 2 * time.Minute

// pushed posts body to its authority's route and returns the options holding
// it, the clock set just after the document.
func pushed(t *testing.T, source string, body []byte) Options {
	t.Helper()
	opts := augurPushOpts(t, "witness")
	opts.Config.Authorities = append(opts.Config.Authorities, pushOpts(t, "witness").Config.Authorities...)
	at := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
	opts.Now = func() time.Time { return at }
	if rec := postTestimonyHTTP(t, opts, source, "witness", body); rec.Code != 202 {
		t.Fatalf("push %s: %d %s", source, rec.Code, rec.Body.String())
	}
	return opts
}

func encoded(t *testing.T, authority summary.Authority, block json.RawMessage) string {
	t.Helper()
	body, err := json.Marshal(struct {
		A summary.Authority
		B json.RawMessage
	}{authority, block})
	if err != nil {
		t.Fatal(err)
	}
	return string(body)
}

// everyDocument is every vendored document of one authority.
func everyDocument(t *testing.T, source, file string) map[string][]byte {
	t.Helper()
	paths, err := filepath.Glob(filepath.Join("..", "..", "testdata", source, "*", file))
	if err != nil || len(paths) == 0 {
		t.Fatalf("no %s documents: %v", source, err)
	}
	out := map[string][]byte{}
	for _, path := range paths {
		body, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		out[filepath.Base(filepath.Dir(path))] = body
	}
	return out
}

// TestAuthorityReadsWhatDecodingWouldGive: over every vendored document, what
// the store answers from its projection is what decoding the body at read time
// answers.
func TestAuthorityReadsWhatDecodingWouldGive(t *testing.T) {
	for name, body := range everyDocument(t, "augur", "verdict.json") {
		opts := pushed(t, augurdoc.Source, body)
		now := opts.now()
		gotAuthority, gotBlock := opts.Testimony.Authority(augurdoc.Source, opts.State, bound, now)
		doc, err := augurdoc.Decode(body)
		if err != nil {
			t.Fatal(err)
		}
		wantAuthority, wantBlock := summary.FromAugur(&augurdoc.Observation{Document: doc, ReceivedAt: now}, nil, bound)
		if got, want := encoded(t, gotAuthority, gotBlock), encoded(t, wantAuthority, wantBlock); got != want {
			t.Errorf("augur %s:\n%s\nwant\n%s", name, got, want)
		}
	}
	for name, body := range everyDocument(t, "simplex", "document.json") {
		opts := pushed(t, simplexdoc.Source, body)
		now := opts.now()
		gotAuthority, gotBlock := opts.Testimony.Authority(simplexdoc.Source, opts.State, bound, now)
		doc, err := simplexdoc.Decode(body)
		if err != nil {
			t.Fatal(err)
		}
		want := summary.FromSimplex(&simplexdoc.Observation{Document: doc, ReceivedAt: now}, nil, bound)
		if got, wanted := encoded(t, gotAuthority, gotBlock), encoded(t, want, nil); got != wanted {
			t.Errorf("simplex %s:\n%s\nwant\n%s", name, got, wanted)
		}
	}
}

// TestAReadDecodesNothing: once a push is accepted the stored bytes are not
// read again, and neither is the sighting recomputed from them.
func TestAReadDecodesNothing(t *testing.T) {
	for source, body := range map[string][]byte{
		simplexdoc.Source: greenDoc(t),
		augurdoc.Source:   augurDoc(t, "red-escalated"),
	} {
		opts := pushed(t, source, body)
		now := opts.now()
		before, beforeBlock := opts.Testimony.Authority(source, opts.State, bound, now)
		if before.Document == nil {
			t.Fatalf("%s: no document after the push", source)
		}
		entry := opts.Testimony.entries[source]
		entry.body = []byte("{")
		opts.Testimony.entries[source] = entry
		after, afterBlock := opts.Testimony.Authority(source, opts.State, bound, now.Add(time.Hour))
		if !reflect.DeepEqual(before, after) || string(beforeBlock) != string(afterBlock) {
			t.Errorf("%s: a read went back to the bytes: %+v", source, after)
		}
	}
}

// TestAReadCannotChangeTheProjection: each read gets its own document header,
// so one summary's sighting is not another's.
func TestAReadCannotChangeTheProjection(t *testing.T) {
	opts := pushed(t, augurdoc.Source, augurDoc(t, "red-escalated"))
	first, _ := opts.Testimony.Authority(augurdoc.Source, opts.State, bound, opts.now())
	first.Document.Severity = "GREEN"
	second, _ := opts.Testimony.Authority(augurdoc.Source, opts.State, time.Hour, opts.now())
	if second.Document.Severity != "RED" || second.StaleAfter != time.Hour || first.StaleAfter != bound {
		t.Errorf("second = %+v %v, first bound %v", second.Document, second.StaleAfter, first.StaleAfter)
	}
}

// TestAuthorityWithoutTestimony: nothing stored, a source that is not an
// authority and a stored body that cannot be read are each unavailable.
func TestAuthorityWithoutTestimony(t *testing.T) {
	store, st, now := NewTestimonyStore(), NewState(), time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
	for _, source := range []string{simplexdoc.Source, augurdoc.Source, "scry"} {
		authority, block := store.Authority(source, st, bound, now)
		if authority.ID != source || authority.Document != nil || block != nil {
			t.Errorf("%s empty: %+v", source, authority)
		}
	}
	for source, body := range map[string]string{
		simplexdoc.Source: `{"apiVersion":"simplex.probe/v9"}`,
		augurdoc.Source:   `{"apiVersion":"augur.verdict/v9"}`,
	} {
		if _, err := store.Accept(source, []byte(body), now, st, now); err != nil {
			t.Fatal(err)
		}
		authority, _ := store.Authority(source, st, bound, now)
		if authority.Document != nil || authority.DetailCode != "schema_major" {
			t.Errorf("%s unreadable: %+v", source, authority)
		}
	}
}

// TestABodyStoredWithoutAProjectionIsStillRead: Accept keeps only the bytes,
// and a read then decodes them.
func TestABodyStoredWithoutAProjectionIsStillRead(t *testing.T) {
	store, st := NewTestimonyStore(), NewState()
	now := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
	for source, body := range map[string][]byte{simplexdoc.Source: greenDoc(t), augurdoc.Source: augurDoc(t, "red-escalated")} {
		if _, err := store.Accept(source, body, now, st, now); err != nil {
			t.Fatal(err)
		}
		authority, _ := store.Authority(source, st, bound, now.Add(time.Hour))
		if authority.Document == nil || !authority.Document.ReceivedAt.Equal(now) {
			t.Errorf("%s: %+v", source, authority.Document)
		}
	}
}
