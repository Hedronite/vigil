// Package jsonbound holds the two things a reader needs to decode an untrusted
// body at its cap without allocating many times its size: a whole-body check
// that refuses repeated member names while holding one hash per name, and list
// decoding that stops at the first element the contract refuses.
//
// A reader runs Check first and then decodes with Option, so the decoder does
// not keep its own copy of every member name.
package jsonbound

import (
	"bytes"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"errors"
	"fmt"
	"hash/maphash"
	"io"
	"slices"
)

// Option is what a decode of a checked body runs with: the names are known to
// be unique, so the decoder is told not to track them again.
func Option() jsontext.Options { return jsontext.AllowDuplicateNames(true) }

var (
	errRepeatedName = errors.New("a member name is repeated")
	errTrailing     = errors.New("data follows the document")
)

// names holds a hash of every member name of the objects still open, and where
// each of those objects starts in the list.
type names struct {
	seed   maphash.Seed
	hashes []uint64
	marks  []int
	buf    []byte
}

// Check reads body as exactly one JSON value and refuses a repeated member name
// in any object. Names are compared unescaped, so two spellings of one name are
// a repeat. The hash is seeded per call, so a body cannot be built to collide.
func Check(body []byte) error {
	dec := jsontext.NewDecoder(bytes.NewBuffer(body), Option())
	seen := &names{seed: maphash.MakeSeed()}
	for {
		if err := seen.step(dec); err != nil {
			return err
		}
		if dec.StackDepth() == 0 {
			return atEnd(dec)
		}
	}
}

// atEnd wants nothing but space after the document.
func atEnd(dec *jsontext.Decoder) error {
	_, err := dec.ReadToken()
	if errors.Is(err, io.EOF) {
		return nil
	}
	return errTrailing
}

// step reads the next member name, or the next token.
func (n *names) step(dec *jsontext.Decoder) error {
	if atName(dec) {
		return n.name(dec)
	}
	token, err := dec.ReadToken()
	if err != nil {
		return fmt.Errorf("read: %w", err)
	}
	switch token.Kind() {
	case jsontext.KindBeginObject:
		n.marks = append(n.marks, len(n.hashes))
	case jsontext.KindEndObject:
		return n.close()
	}
	return nil
}

// atName says whether the next thing to read is a member name.
func atName(dec *jsontext.Decoder) bool {
	kind, length := dec.StackIndex(dec.StackDepth())
	return kind == jsontext.KindBeginObject && length%2 == 0 && dec.PeekKind() == jsontext.KindString
}

func (n *names) name(dec *jsontext.Decoder) error {
	raw, err := dec.ReadValue()
	if err != nil {
		return fmt.Errorf("read a name: %w", err)
	}
	n.buf, err = jsontext.AppendUnquote(n.buf[:0], raw)
	if err != nil {
		return fmt.Errorf("unquote a name: %w", err)
	}
	n.hashes = append(n.hashes, maphash.Bytes(n.seed, n.buf))
	return nil
}

// close looks for a repeat among the names of the object that just ended and
// forgets them.
func (n *names) close() error {
	mark := n.marks[len(n.marks)-1]
	n.marks = n.marks[:len(n.marks)-1]
	own := n.hashes[mark:]
	slices.Sort(own)
	if len(slices.Compact(own)) != len(n.hashes)-mark {
		return errRepeatedName
	}
	n.hashes = n.hashes[:mark]
	return nil
}

// chunk bounds the piece a list is collected in, and so what is held twice.
const chunk = 4096

// list collects elements in pieces and joins them once, at their own size. A
// slice grown by appending allocates several times what it ends up holding.
type list[T any] struct {
	full [][]T
	last []T
}

func (l *list[T]) add(value T) {
	if len(l.last) == cap(l.last) {
		if len(l.last) > 0 {
			l.full = append(l.full, l.last)
		}
		l.last = make([]T, 0, min(max(2*cap(l.last), 4), chunk))
	}
	l.last = append(l.last, value)
}

// join returns every element in order, in a slice that is never nil.
func (l *list[T]) join() []T {
	if l.last == nil {
		return []T{}
	}
	if len(l.full) == 0 {
		return l.last
	}
	return slices.Concat(append(l.full, l.last)...)
}

// Each reads one array from dec an element at a time and hands each to check,
// so an element the contract refuses ends the read where it stands and only
// what check returns is kept. The result is empty, never nil.
func Each[In, Out any](dec *jsontext.Decoder, check func(index int, element *In) (Out, error)) ([]Out, error) {
	if err := begin(dec); err != nil {
		return nil, err
	}
	var out list[Out]
	for i := 0; dec.PeekKind() != jsontext.KindEndArray; i++ {
		element := new(In)
		if err := json.UnmarshalDecode(dec, element); err != nil {
			return nil, fmt.Errorf("[%d]: %w", i, err)
		}
		kept, err := check(i, element)
		if err != nil {
			return nil, err
		}
		out.add(kept)
	}
	return out.join(), end(dec)
}

func begin(dec *jsontext.Decoder) error {
	token, err := dec.ReadToken()
	if err != nil {
		return fmt.Errorf("read a list: %w", err)
	}
	if token.Kind() != jsontext.KindBeginArray {
		return errors.New("not a list")
	}
	return nil
}

func end(dec *jsontext.Decoder) error {
	if _, err := dec.ReadToken(); err != nil {
		return fmt.Errorf("end a list: %w", err)
	}
	return nil
}

var (
	// ErrRefusedString means a string the contract does not admit.
	ErrRefusedString = errors.New("a string is not admitted")
	// ErrRepeatedString means a string the list already holds.
	ErrRepeatedString = errors.New("a string is repeated")
)

// Strings reads one list of distinct strings an element at a time, and stops at
// the first element valid refuses or the list already holds, so nothing is
// kept that the contract will not take. A null list is nil and an empty one is
// not. An error carries the element's index, never its value.
func Strings(dec *jsontext.Decoder, valid func(string) bool) ([]string, error) {
	if dec.PeekKind() == jsontext.KindNull {
		return nil, dec.SkipValue()
	}
	if err := begin(dec); err != nil {
		return nil, err
	}
	seed := maphash.MakeSeed()
	out := newDistinct(func(s string) uint64 { return maphash.String(seed, s) })
	for i := 0; dec.PeekKind() != jsontext.KindEndArray; i++ {
		if err := admit(dec, valid, out); err != nil {
			return nil, fmt.Errorf("[%d]: %w", i, err)
		}
	}
	return out.held.join(), end(dec)
}

// admit reads the next string and keeps it, unless it is refused.
func admit(dec *jsontext.Decoder, valid func(string) bool, out *distinct) error {
	value, err := element(dec)
	if err != nil {
		return err
	}
	if !valid(value) {
		return ErrRefusedString
	}
	if !out.add(value) {
		return ErrRepeatedString
	}
	return nil
}

// distinct collects strings that must not repeat. Beside the list it keeps a
// seeded hash of each, half the size of a set of the strings, and looks through
// the list only when two hashes meet.
type distinct struct {
	hash func(string) uint64
	seen map[uint64]struct{}
	held list[string]
}

func newDistinct(hash func(string) uint64) *distinct {
	return &distinct{hash: hash, seen: map[uint64]struct{}{}}
}

// add keeps value unless the list already holds it.
func (d *distinct) add(value string) bool {
	key := d.hash(value)
	if _, met := d.seen[key]; met && d.holds(value) {
		return false
	}
	d.seen[key] = struct{}{}
	d.held.add(value)
	return true
}

func (d *distinct) holds(value string) bool {
	for _, piece := range d.held.full {
		if slices.Contains(piece, value) {
			return true
		}
	}
	return slices.Contains(d.held.last, value)
}

// element reads one string. A null element is the empty string, as the decoder
// reads null into a string.
func element(dec *jsontext.Decoder) (string, error) {
	token, err := dec.ReadToken()
	if err != nil {
		return "", fmt.Errorf("read: %w", err)
	}
	switch token.Kind() {
	case jsontext.KindString:
		return token.String(), nil
	case jsontext.KindNull:
		return "", nil
	}
	return "", errors.New("not a string")
}
