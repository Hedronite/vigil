package server

import "time"

// identity is what a file's stat says about which file it is and whether it
// has changed. A producer replaces its document by rename, which is a new
// inode, and a rewrite in place moves the size or the time.
type identity struct {
	device, inode uint64
	size          int64
	modified      time.Time
}

type cachedFile struct {
	identity identity
	value    any
}

// Cached returns what load made of the file at path, kept under key, and calls
// load again only when the file's device, inode, size or modification time has
// changed. The stat is taken before load reads, so a file replaced in between
// is read again next time. An answer that came with an error is not kept. Keys
// are configured sources, so the memory is bounded by the configuration.
func Cached[T any](s *State, key, path string, load func() (T, error)) (T, error) {
	now, known := identify(path)
	if known {
		if value, ok := s.cached(key, now).(T); ok {
			return value, nil
		}
	}
	value, err := load()
	if err == nil && known {
		s.keep(key, now, value)
	}
	return value, err
}

func (s *State) cached(key string, now identity) any {
	s.mu.Lock()
	defer s.mu.Unlock()
	held, ok := s.files[key]
	if !ok || held.identity != now {
		return nil
	}
	return held.value
}

func (s *State) keep(key string, now identity, value any) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.files[key] = cachedFile{identity: now, value: value}
}
