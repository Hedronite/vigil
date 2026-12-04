package server

import (
	"crypto/sha256"
	"time"
)

// settle is how far in the past a file's times must be, when it is looked at,
// before what was read of it is trusted without reading it again. Two writes
// inside one timestamp tick can leave every other part of the identity alike,
// which git's index has to allow for in the same way.
const settle = time.Second

// identity is what a file's stat says about which file it is and whether it
// has changed. A rename onto the path is another inode. A write, a chmod or a
// restored modification time moves the change time, which cannot be set back.
type identity struct {
	device, inode uint64
	size          int64
	modified      time.Time
	changed       time.Time
}

// settledAt says whether both times were more than settle before at.
func (id identity) settledAt(at time.Time) bool {
	return at.Sub(id.modified) > settle && at.Sub(id.changed) > settle
}

// File is what serve keeps of one file: what was made of its bytes, their
// SHA-256 and the modification time they were read with.
type File[T any] struct {
	Value    T
	Sum      [32]byte
	Modified time.Time
}

type cachedFile struct {
	identity identity
	settled  bool
	file     any
}

// Cached answers as reading the file at path now would, and does less when it
// can. While the file's identity is the one kept under key, and had settled
// when it was taken, the file is not opened. Otherwise read is called, and
// project only when the bytes differ from the kept ones. A failed read is not
// kept. The stat is taken before the read, so a file replaced in between is
// read again next time. One caller at a time works on a key, so callers that
// arrive after a change share one projection. Keys are configured sources, so
// the memory is bounded by the configuration.
func Cached[T any](s *State, key, path string, read func() ([]byte, time.Time, error), project func([]byte) T) (File[T], error) {
	defer s.turn(key)()
	at := s.Clock()
	now, known := s.identify(path)
	held := s.cached(key)
	kept, found := held.file.(File[T])
	if found && known && held.settled && held.identity == now {
		return kept, nil
	}
	body, modified, err := read()
	if err != nil {
		return File[T]{}, err
	}
	file := File[T]{Sum: sha256.Sum256(body), Modified: modified}
	if found && kept.Sum == file.Sum {
		file.Value = kept.Value
	} else {
		file.Value = project(body)
	}
	if known {
		s.keep(key, cachedFile{identity: now, settled: now.settledAt(at), file: file})
	}
	return file, nil
}

// turn waits until no other caller is working on key, and returns what ends
// this caller's turn.
func (s *State) turn(key string) func() {
	s.mu.Lock()
	next, ok := s.turns[key]
	if !ok {
		next = make(chan struct{}, 1)
		s.turns[key] = next
	}
	s.mu.Unlock()
	next <- struct{}{}
	return func() { <-next }
}

func (s *State) cached(key string) cachedFile {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.files[key]
}

func (s *State) keep(key string, held cachedFile) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.files[key] = held
}
