package simplexdoc

import (
	"encoding/json/v2"
	"testing"
)

// TestANullHostListIsNilAndAnEmptyOneIsNot: the list keeps the difference the
// document made; the document check refuses both.
func TestANullHostListIsNilAndAnEmptyOneIsNot(t *testing.T) {
	for body, wantNil := range map[string]bool{`null`: true, `[]`: false} {
		var got hostList
		if err := json.Unmarshal([]byte(body), &got); err != nil || (got == nil) != wantNil || len(got) != 0 {
			t.Errorf("%s: %#v %v, nil wanted %v", body, got, err, wantNil)
		}
	}
}
