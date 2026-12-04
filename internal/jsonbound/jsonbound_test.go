package jsonbound_test

import (
	"encoding/json/jsontext"
	"encoding/json/v2"
	"errors"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/Hedronite/vigil/internal/jsonbound"
)

// checkCases are bodies and whether one reading of them is possible.
var checkCases = map[string]bool{
	`{}`:                                true,
	`[]`:                                true,
	` 1 `:                               true,
	`"a"`:                               true,
	`null`:                              true,
	"{\"a\":1}\n":                       true,
	`{"a":1,"b":2}`:                     true,
	`{"a":{"a":1},"b":{"a":1}}`:         true,
	`[{"a":1},{"a":1}]`:                 true,
	`{"a":["a","a"],"b":"a"}`:           true,
	`{"a":1,"A":2}`:                     true,
	`{"a":{},"b":[],"c":null,"d":true}`: true,
	``:                                  false,
	`   `:                               false,
	`{`:                                 false,
	`{"a":1`:                            false,
	`{"a"}`:                             false,
	`{"a":}`:                            false,
	`{a:1}`:                             false,
	`{1:1}`:                             false,
	`[1,]`:                              false,
	`]`:                                 false,
	`{}{}`:                              false,
	`{} x`:                              false,
	`1 2`:                               false,
	`{"a":1,"a":2}`:                     false,
	`{"a":1,"b":2,"a":3}`:               false,
	`{"a":1,"` + "\\" + `u0061":2}`:     false,
	`{"x":{"y":1,"y":2}}`:               false,
	`[{"y":1,"y":2}]`:                   false,
	`{"a":{"b":1},"a":2}`:               false,
	`{"a":1,"x":{"a":1},"a":1}`:         false,
	"{\"a\":\"\xff\"}":                  false,
	"{\"\xff\":1}":                      false,
}

// TestCheck: Check accepts exactly what the decoder's own default accepts.
func TestCheck(t *testing.T) {
	for body, want := range checkCases {
		if got := jsonbound.Check([]byte(body)) == nil; got != want {
			t.Errorf("%q: accepted %v, want %v", body, got, want)
		}
		if got := jsontext.Value(body).IsValid(); got != want {
			t.Errorf("%q: the decoder says %v, so the case is wrong", body, got)
		}
	}
}

func FuzzCheckAgreesWithTheDecoder(f *testing.F) {
	for body := range checkCases {
		f.Add([]byte(body))
	}
	f.Fuzz(func(t *testing.T, body []byte) {
		got, want := jsonbound.Check(body) == nil, jsontext.Value(body).IsValid()
		if got != want {
			t.Fatalf("%q: accepted %v, the decoder says %v", body, got, want)
		}
	})
}

func TestCheckRefusesDeepNesting(t *testing.T) {
	body := strings.Repeat("[", 20000) + strings.Repeat("]", 20000)
	if jsonbound.Check([]byte(body)) == nil {
		t.Fatal("nesting past the decoder's limit was accepted")
	}
}

// numbers keeps each element doubled and refuses a negative one.
type numbers []int

var errNegative = errors.New("negative")

func (n *numbers) UnmarshalJSONFrom(dec *jsontext.Decoder) (err error) {
	*n, err = jsonbound.Each(dec, func(i int, v *int) (int, error) {
		if *v < 0 {
			return 0, errNegative
		}
		return *v*10 + i, nil
	})
	return err
}

func TestEach(t *testing.T) {
	var got numbers
	if err := json.Unmarshal([]byte(`[4,5,6]`), &got); err != nil || !slices.Equal(got, numbers{40, 51, 62}) {
		t.Fatalf("%v %v", got, err)
	}
	if err := json.Unmarshal([]byte(`[]`), &got); err != nil || got == nil || len(got) != 0 {
		t.Fatalf("empty: %#v %v", got, err)
	}
	// The element after the refused one is not an int, so reading on would
	// report another error.
	if err := json.Unmarshal([]byte(`[1,-1,"x"]`), &got); !errors.Is(err, errNegative) {
		t.Fatalf("refusal: %v", err)
	}
	for _, body := range []string{`{}`, `1`, `[1,"x"]`} {
		if err := json.Unmarshal([]byte(body), &got); err == nil {
			t.Errorf("%s: accepted", body)
		}
	}
}

// strict is a list that takes anything but "no".
type strict []string

func (l *strict) UnmarshalJSONFrom(dec *jsontext.Decoder) (err error) {
	*l, err = jsonbound.Strings(dec, func(s string) bool { return s != "no" })
	return err
}

func TestStrings(t *testing.T) {
	var doc struct {
		A strict `json:"a"`
	}
	read := func(body string) error {
		doc.A = strict{"stale"}
		return json.Unmarshal([]byte(body), &doc)
	}
	if err := read(`{"a":["x","y\n",null]}`); err != nil || !slices.Equal(doc.A, strict{"x", "y\n", ""}) {
		t.Fatalf("%q %v", doc.A, err)
	}
	if err := read(`{"a":[]}`); err != nil || doc.A == nil || len(doc.A) != 0 {
		t.Fatalf("empty: %#v %v", doc.A, err)
	}
	if err := read(`{"a":null}`); err != nil || doc.A != nil {
		t.Fatalf("null: %#v %v", doc.A, err)
	}
	for _, body := range []string{`{"a":1}`, `{"a":"x"}`, `{"a":["x",2]}`, `{"a":{}}`} {
		if err := read(body); err == nil {
			t.Errorf("%s: accepted", body)
		}
	}
}

// TestStringsStopsAtTheFirstRefusal: the element after the refused one is not
// a string, so reading on would report that instead.
func TestStringsStopsAtTheFirstRefusal(t *testing.T) {
	for body, want := range map[string]error{
		`["x","no",1]`:     jsonbound.ErrRefusedString,
		`["x","y","x",1]`:  jsonbound.ErrRepeatedString,
		`[null,null,1]`:    jsonbound.ErrRepeatedString,
		`["x","\u0078",1]`: jsonbound.ErrRepeatedString,
	} {
		var got strict
		if err := json.Unmarshal([]byte(body), &got); !errors.Is(err, want) || got != nil {
			t.Errorf("%s: %q %v, want %v", body, got, err, want)
		}
	}
}

// TestListsKeepOrderAndSizeAcrossPieces: a list longer than a piece comes back
// whole, in order and without slack, and an element refused in a later piece
// still refuses the list.
func TestListsKeepOrderAndSizeAcrossPieces(t *testing.T) {
	for _, size := range []int{1, 4, 5, 4095, 4096, 4097, 20000} {
		want := make(strict, size)
		for i := range want {
			want[i] = strconv.Itoa(i)
		}
		body, err := json.Marshal(want)
		if err != nil {
			t.Fatal(err)
		}
		var got strict
		if err := json.Unmarshal(body, &got); err != nil || !slices.Equal(got, want) {
			t.Fatalf("%d strings: %d back, %v", size, len(got), err)
		}
		if size > 4096 && cap(got) >= size+4096 {
			t.Fatalf("%d strings in a slice of %d", size, cap(got))
		}
		var doubled numbers
		numbered := "[" + strings.Join(want, ",") + "]"
		if err := json.Unmarshal([]byte(numbered), &doubled); err != nil || len(doubled) != size || doubled[size-1] != (size-1)*11 {
			t.Fatalf("%d numbers: %d back, %v", size, len(doubled), err)
		}
	}
	many := make([]string, 20000)
	for i := range many {
		many[i] = strconv.Itoa(i)
	}
	long := `["` + strings.Join(many, `","`) + `",1]`
	var got strict
	if err := json.Unmarshal([]byte(long), &got); err == nil {
		t.Fatal("a number among the strings was accepted")
	}
}
