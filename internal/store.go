package internal

import (
	"sync"
	"time"
)

type Entry struct {
	Values    []byte
	ExpiresAt time.Time
}

type SetCondition int

const (
	SetAlways SetCondition = iota
	SetIfNotExists
	SetIfExists
)

type Store struct {
	mu     sync.Mutex
	values map[string]Entry
}

func NewStore() *Store {
	return &Store{
		values: make(map[string]Entry),
	}
}

func (s *Store) ensureMap() {
	if s.values == nil {
		s.values = make(map[string]Entry)
	}
}

func (s *Store) purgeExpiredLocked(key string, now time.Time) bool {
	entry, exists := s.values[key]
	if !exists {
		return false
	}

	if !entry.ExpiresAt.IsZero() && !now.Before(entry.ExpiresAt) {
		delete(s.values, key)
		return false
	}

	return true
}

func (s *Store) Set(key string, value []byte) {
	s.SetWithOption(key, value, time.Time{}, SetAlways, false)
}

func (s *Store) SetWithOption(
	key string,
	value []byte,
	expiresAt time.Time,
	condition SetCondition,
	keepTTL bool,
) bool {
	copied := copyBytes(value)

	s.mu.Lock()
	defer s.mu.Unlock()
	s.ensureMap()

	exists := s.purgeExpiredLocked(key, time.Now())

	if condition == SetIfNotExists && exists {
		return false
	}
	if condition == SetIfExists && !exists {
		return false
	}

	if keepTTL && exists {
		expiresAt = s.values[key].ExpiresAt
	}

	s.values[key] = Entry{
		Values:    copied,
		ExpiresAt: expiresAt,
	}

	return true
}

func copyBytes(value []byte) []byte {
	return append([]byte(nil), value...)
}

// Get returns a copy of the value associated with key.
func (s *Store) Get(key string) ([]byte, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()

	if !s.purgeExpiredLocked(key, time.Now()) {
		return nil, false
	}

	return copyBytes(s.values[key].Values), true
}

// Del removes one or more keys.
// Returns the number of keys actually removed.
func (s *Store) Del(keys ...string) int64 {
	s.mu.Lock()
	defer s.mu.Unlock()

	var deleted int64
	now := time.Now()

	for _, key := range keys {
		if s.purgeExpiredLocked(key, now) {
			delete(s.values, key)
			deleted++
		}
	}

	return deleted
}

// Exists returns the number of existing keys.
// Repeated keys are counted repeatedly.
func (s *Store) Exists(keys ...string) int64 {
	s.mu.Lock()
	defer s.mu.Unlock()

	var count int64
	now := time.Now()

	for _, key := range keys {
		if s.purgeExpiredLocked(key, now) {
			count++
		}
	}

	return count
}

// Type returns the data type associated with a key.
func (s *Store) Type(key string) string {
	s.mu.Lock()
	defer s.mu.Unlock()

	if s.purgeExpiredLocked(key, time.Now()) {
		return "string"
	}

	return "none"
}

func (s *Store) Expire(key string, ttl time.Duration) bool {
	s.mu.Lock()
	defer s.mu.Unlock()

	now := time.Now()
	if !s.purgeExpiredLocked(key, now) {
		return false
	}

	if ttl <= 0 {
		delete(s.values, key)
		return true
	}

	entry := s.values[key]
	entry.ExpiresAt = now.Add(ttl)
	s.values[key] = entry

	return true
}

func (s *Store) TTL(key string) int64 {
	s.mu.Lock()
	defer s.mu.Unlock()

	now := time.Now()
	if !s.purgeExpiredLocked(key, now) {
		return -2
	}

	expiresAt := s.values[key].ExpiresAt
	if expiresAt.IsZero() {
		return -1
	}

	remaining := expiresAt.Sub(now)
	if remaining <= 0 {
		delete(s.values, key)
		return -2
	}

	return int64(remaining / time.Second)
}

func (s *Store) Persist(key string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()

	if !s.purgeExpiredLocked(key, time.Now()) {
		return false
	}

	entry := s.values[key]
	if entry.ExpiresAt.IsZero() {
		return false
	}

	entry.ExpiresAt = time.Time{}
	s.values[key] = entry

	return true
}
