package internal

import "sync"

type Store struct {
	mu     sync.RWMutex
	values map[string][]byte
}

func NewStore() *Store {
	return &Store{
		values: make(map[string][]byte),
	}
}

// Set stores a value for the given key.
// The value is copied to avoid retaining references
// to the TCP connection's reusable input buffer.
func (s *Store) Set(key string, value []byte) {
	copied := make([]byte, len(value))
	copy(copied, value)

	s.mu.Lock()
	defer s.mu.Unlock()

	if s.values == nil {
		s.values = make(map[string][]byte)
	}

	s.values[key] = copied
}

// Get returns a copy of the value associated with key.
func (s *Store) Get(key string) ([]byte, bool) {
	s.mu.RLock()
	defer s.mu.RUnlock()

	value, exists := s.values[key]
	if !exists {
		return nil, false
	}

	copied := make([]byte, len(value))
	copy(copied, value)

	return copied, true
}

// Del removes one or more keys.
// Returns the number of keys actually removed.
func (s *Store) Del(keys ...string) int64 {
	s.mu.Lock()
	defer s.mu.Unlock()

	var deleted int64

	for _, key := range keys {
		if _, exists := s.values[key]; exists {
			delete(s.values, key)
			deleted++
		}
	}

	return deleted
}

// Exists returns the number of existing keys.
// Repeated keys are counted repeatedly.
func (s *Store) Exists(keys ...string) int64 {
	s.mu.RLock()
	defer s.mu.RUnlock()

	var count int64

	for _, key := range keys {
		if _, exists := s.values[key]; exists {
			count++
		}
	}

	return count
}

// Type returns the data type associated with a key.
func (s *Store) Type(key string) string {
	s.mu.RLock()
	defer s.mu.RUnlock()

	if _, exists := s.values[key]; exists {
		return "string"
	}

	return "none"
}
