package server

import (
	"crypto/sha256"
	"sync"
	"time"
)

// State holds in-memory serve sighting times for the documents being served.
type State struct {
	mu        sync.Mutex
	sightings map[string]sighting
}

// sighting is the document one key holds now and when it was first seen.
type sighting struct {
	generated time.Time
	body      [32]byte
	at        time.Time
}

// NewState returns an empty serve state.
func NewState() *State {
	return &State{sightings: map[string]sighting{}}
}

// ReceivedAt returns when the document now held under a key was first sighted.
// A key holds one sighting: a document with another generated_at or other bytes
// replaces it. Keys are the configured sources and hosts, so the memory is
// bounded by the configuration and not by how often a document changes.
func (s *State) ReceivedAt(authority string, generated time.Time, body []byte, sighted time.Time) time.Time {
	sum := sha256.Sum256(body)
	s.mu.Lock()
	defer s.mu.Unlock()
	if held, ok := s.sightings[authority]; ok && held.body == sum && held.generated.Equal(generated) {
		return held.at
	}
	at := sighted.UTC()
	s.sightings[authority] = sighting{generated: generated, body: sum, at: at}
	return at
}
