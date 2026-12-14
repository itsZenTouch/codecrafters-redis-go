package internal

import (
	"errors"
	"sync"
	"time"
)

const (
	StringKind = "string"
	ListKind   = "list"
	StreamKind = "stream"
)

type Entry struct {
	Kind      string
	Values    []byte
	List      [][]byte
	Stream    []StreamEntry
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
	cond   *sync.Cond
	values map[string]Entry
}

func NewStore() *Store {
	s := &Store{
		values: make(map[string]Entry),
	}
	s.cond = sync.NewCond(&s.mu)
	return s
}

func (s *Store) ensureMap() {
	if s.values == nil {
		s.values = make(map[string]Entry)
	}
}

func (s *Store) isExpired(entry Entry, now time.Time) bool {
	return !entry.ExpiresAt.IsZero() && !now.Before(entry.ExpiresAt)
}

// purgeExpiredLocked removes an expired key. Caller must hold s.mu.
func (s *Store) purgeExpiredLocked(key string, now time.Time) bool {
	entry, exists := s.values[key]
	if !exists {
		return false
	}

	if s.isExpired(entry, now) {
		delete(s.values, key)
		return false
	}

	return true
}

// Set stores a string without expiration, replacing any previous value and TTL.
func (s *Store) Set(key string, value []byte) {
	s.SetWithOption(key, value, time.Time{}, SetAlways, false)
}

// SetWithOptions atomically applies SET conditions and expiration.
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
		Kind:      StringKind,
		Values:    copied,
		ExpiresAt: expiresAt,
	}

	return true
}

func copyBytes(value []byte) []byte {
	return append([]byte(nil), value...)
}

// Get returns a copy of a string value. It reports false for missing keys and
// keys whose value is not a string. Use GetString to distinguish those cases.
func (s *Store) Get(key string) ([]byte, bool) {
	value, exists, wrongType := s.GetString(key)
	return value, exists && !wrongType
}

// GetString returns (value, exists, wrongType).
func (s *Store) GetString(key string) ([]byte, bool, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.purgeExpiredLocked(key, time.Now()) {
		return nil, false, false
	}

	entry := s.values[key]
	if entry.Kind != StringKind {
		return nil, true, true
	}
	return copyBytes(entry.Values), true, false
}

// Push inserts values at the left or right side of a list. The input order is
// preserved for RPUSH; repeated LPUSH semantics are applied for the left side.
// It returns the resulting length and whether the existing key had the wrong type.
func (s *Store) Push(key string, values [][]byte, left bool) (int64, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.ensureMap()

	now := time.Now()
	exists := s.purgeExpiredLocked(key, now)
	entry := s.values[key]
	if exists && entry.Kind != ListKind {
		return 0, true
	}

	if !exists {
		entry = Entry{Kind: ListKind, List: make([][]byte, 0, len(values))}
	}

	if left {
		updated := make([][]byte, 0, len(entry.List)+len(values))
		for i := len(values) - 1; i >= 0; i-- {
			updated = append(updated, copyBytes(values[i]))
		}
		updated = append(updated, entry.List...)
		entry.List = updated
	} else {
		for _, value := range values {
			entry.List = append(entry.List, copyBytes(value))
		}
	}

	s.values[key] = entry
	s.cond.Broadcast()
	return int64(len(entry.List)), false
}

// Pop removes up to count elements from one side. For right pops with count > 1,
// the returned elements are ordered from the rightmost element inward.
// It returns (values, keyExists, wrongType).
func (s *Store) Pop(key string, count int, left bool) ([][]byte, bool, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()

	if !s.purgeExpiredLocked(key, time.Now()) {
		return nil, false, false
	}

	entry := s.values[key]
	if entry.Kind != ListKind {
		return nil, true, true
	}

	if count <= 0 {
		return [][]byte{}, true, false
	}
	if count > len(entry.List) {
		count = len(entry.List)
	}

	popped := make([][]byte, count)
	if left {
		for i := 0; i < count; i++ {
			popped[i] = copyBytes(entry.List[i])
		}
		entry.List = entry.List[count:]
	} else {
		for i := 0; i < count; i++ {
			popped[i] = append([]byte(nil), entry.List[len(entry.List)-1-i]...)
		}
		entry.List = entry.List[:len(entry.List)-count]
	}

	if len(entry.List) == 0 {
		delete(s.values, key)
	} else {
		s.values[key] = entry
	}
	return popped, true, false
}

// BLPop removes and returns the first element from the first non-empty list.
// It blocks until an element is available or timeout expires.
// A timeout of zero means wait indefinitely.
//
// Returns (key, value, found, wrongType).
func (s *Store) BLPop(keys []string, timeout time.Duration) (string, []byte, bool, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()

	deadline := time.Time{}
	if timeout > 0 {
		deadline = time.Now().Add(timeout)
	}

	for {
		now := time.Now()
		for _, key := range keys {
			if !s.purgeExpiredLocked(key, now) {
				continue
			}

			entry := s.values[key]

			if entry.Kind != ListKind {
				return "", nil, false, true
			}

			if len(entry.List) == 0 {
				continue
			}

			value := copyBytes(entry.List[0])
			entry.List = entry.List[1:]

			if len(entry.List) == 0 {
				delete(s.values, key)
			} else {
				s.values[key] = entry
			}

			return key, value, true, false
		}

		if timeout > 0 && !time.Now().Before(deadline) {
			return "", nil, false, false
		}

		if timeout == 0 {
			s.cond.Wait()
			continue
		}

		remaining := time.Until(deadline)

		timer := time.AfterFunc(remaining, func() {
			s.mu.Lock()
			s.cond.Broadcast()
			s.mu.Unlock()
		})

		s.cond.Wait()
		timer.Stop()
	}
}

// Range returns an inclusive LRANGE slice. Negative indexes are relative to the end.
func (s *Store) Range(key string, start, stop int64) ([][]byte, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()

	if !s.purgeExpiredLocked(key, time.Now()) {
		return [][]byte{}, false
	}
	entry := s.values[key]
	if entry.Kind != ListKind {
		return nil, true
	}

	length := int64(len(entry.List))
	if start < 0 {
		start += length
	}
	if stop < 0 {
		stop += length
	}
	if start < 0 {
		start = 0
	}
	if stop >= length {
		stop = length - 1
	}
	if length == 0 || stop >= length || start > stop {
		return [][]byte{}, false
	}

	result := make([][]byte, 0, stop-start+1)
	for i := start; i <= stop; i++ {
		result = append(result, copyBytes(entry.List[i]))
	}

	return result, false
}

// ListLen returns (length, wrongType). A missing key has length zero.
func (s *Store) ListLen(key string) (int64, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()

	if !s.purgeExpiredLocked(key, time.Now()) {
		return 0, false
	}

	entry := s.values[key]
	if entry.Kind != ListKind {
		return 0, true
	}

	return int64(len(entry.List)), false
}

// Index returns (value, exists, wrongType). Negative indexes count from the end.
func (s *Store) Index(key string, index int64) ([]byte, bool, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()

	if !s.purgeExpiredLocked(key, time.Now()) {
		return nil, false, false
	}
	entry := s.values[key]
	if entry.Kind != ListKind {
		return nil, true, true
	}

	length := int64(len(entry.List))
	if index < 0 {
		index += length
	}
	if index < 0 || index >= length {
		return nil, false, false
	}

	return copyBytes(entry.List[index]), true, false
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
	if !s.purgeExpiredLocked(key, time.Now()) {
		return "none"
	}
	return s.values[key].Kind
}

// Expire sets a relative expiration. A non-positive duration deletes the key.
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

// TTL returns -2 for missing/expired, -1 for persistent, otherwise floor(seconds).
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

// StreamIDError categorizes XADD ID validation failures so the command layer
// can map each category to its Redis error message.
type StreamIDError int

const (
	StreamIDOK StreamIDError = iota
	StreamIDInvalid
	StreamIDZero
	StreamIDTooSmall
	StreamIDWrongType
)

// errStreamIDTooSmall is returned internally when an explicit or partial ID
// does not exceed the stream's top entry.
var errStreamIDTooSmall = errors.New("stream ID is not greater than the top entry")

// errStreamIDOverflow is returned internally when an auto-generated sequence
// cannot be incremented.
var errStreamIDOverflow = errors.New("stream ID sequence overflow")

// AddStreamEntry appends one entry to the stream at key, creating the stream
// if needed. The TTL of an existing stream is preserved. Auto IDs ("*" and
// "<milliseconds>-*") are generated here, under the lock, against the current
// top entry, so concurrent XADD calls always produce strictly increasing IDs.
// It returns the ID of the new entry and a StreamIDError category (StreamIDOK
// on success).
func (s *Store) AddStreamEntry(key string, id parsedXADDID, fields [][]byte) (StreamID, StreamIDError) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.ensureMap()

	now := time.Now()
	exists := s.purgeExpiredLocked(key, now)
	entry := s.values[key]
	if exists && entry.Kind != StreamKind {
		return StreamID{}, StreamIDWrongType
	}
	if !exists {
		entry = Entry{Kind: StreamKind}
	}

	top := zeroStreamID
	if n := len(entry.Stream); n > 0 {
		top = entry.Stream[n-1].ID
	}

	var newID StreamID
	switch id.Kind {
	case autoStreamIDFull:
		newID = resolveFullAutoID(uint64(now.UnixMilli()), top)
	case autoStreamIDPartial:
		resolved, err := resolvePartialID(id.Milliseconds, top)
		if err != nil {
			if errors.Is(err, errStreamIDOverflow) {
				return StreamID{}, StreamIDInvalid
			}
			return StreamID{}, StreamIDTooSmall
		}
		newID = resolved
	default:
		if id.ID == zeroStreamID {
			return StreamID{}, StreamIDZero
		}
		if id.ID.Compare(top) <= 0 {
			return StreamID{}, StreamIDTooSmall
		}
		newID = id.ID
	}

	copied := make([][]byte, len(fields))
	for i, field := range fields {
		copied[i] = copyBytes(field)
	}
	entry.Stream = append(entry.Stream, StreamEntry{ID: newID, Fields: copied})
	s.values[key] = entry
	s.cond.Broadcast()
	return newID, StreamIDOK
}

// RangeStream returns deep copies of the stream entries whose IDs lie within
// the inclusive range [start, end], in ascending ID order (the order entries
// are stored). A negative count means no limit; a count of zero returns no
// entries (mirroring XRANGE ... COUNT 0). It returns (entries, wrongType);
// a missing or expired key yields an empty, non-nil slice with wrongType
// false.
func (s *Store) RangeStream(key string, start, end StreamID, count int64) ([]StreamEntry, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()

	if !s.purgeExpiredLocked(key, time.Now()) {
		return []StreamEntry{}, false
	}
	entry := s.values[key]
	if entry.Kind != StreamKind {
		return nil, true
	}
	if count == 0 {
		return []StreamEntry{}, false
	}

	// Entries are stored in strictly ascending ID order (XADD invariant),
	// so a linear scan stopping at the first ID beyond end is correct.
	result := []StreamEntry{}
	for _, candidate := range entry.Stream {
		if candidate.ID.Compare(end) > 0 {
			break
		}
		if candidate.ID.Compare(start) < 0 {
			continue
		}
		fields := make([][]byte, len(candidate.Fields))
		for i, field := range candidate.Fields {
			fields[i] = copyBytes(field)
		}
		result = append(result, StreamEntry{ID: candidate.ID, Fields: fields})
		if count > 0 && int64(len(result)) >= count {
			break
		}
	}
	return result, false
}

// streamReadResult is the per-stream outcome of an XREAD: the requested key
// plus deep copies of its new entries (IDs strictly greater than the start).
type streamReadResult struct {
	Key     string
	Entries []StreamEntry
}

// ReadStreams implements XREAD. ids[i] is the exclusive start ID for
// keys[i]; dollar[i] marks a "$" ID, resolved on the first pass (under the
// lock, before any wait) to that stream's current top entry (zeroStreamID
// for a missing/empty stream). Pass a nil timeout for a non-blocking read,
// a zero timeout for BLOCK 0 (wait forever), or a positive timeout to wait
// at most that long. It collects new entries from every requested stream
// that has any (in request order), up to count entries per stream; a
// negative count means no limit. It returns (results, wrongType); results is
// empty when nothing was found (immediately, or after the timeout for a
// blocking read). A wrong-type key returns wrongType immediately, mirroring
// BLPop.
func (s *Store) ReadStreams(keys []string, ids []StreamID, dollar []bool, count int64, timeout *time.Duration) ([]streamReadResult, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()

	// Resolve "$" against the top entry as of this call, while holding the
	// lock and before any wait: entries appended later are then seen as
	// "new" on recheck, and entries already present are correctly excluded.
	resolved := make([]StreamID, len(keys))
	copy(resolved, ids)
	dollarResolved := false

	deadline := time.Time{}
	if timeout != nil && *timeout > 0 {
		deadline = time.Now().Add(*timeout)
	}

	for {
		now := time.Now()

		if !dollarResolved {
			for i, key := range keys {
				if !dollar[i] || !s.purgeExpiredLocked(key, now) {
					continue
				}
				entry := s.values[key]
				if entry.Kind != StreamKind {
					return nil, true
				}
				if n := len(entry.Stream); n > 0 {
					resolved[i] = entry.Stream[n-1].ID
				} else {
					resolved[i] = zeroStreamID
				}
			}
			dollarResolved = true
		}

		var results []streamReadResult
		for i, key := range keys {
			if !s.purgeExpiredLocked(key, now) {
				continue
			}
			entry := s.values[key]
			if entry.Kind != StreamKind {
				return nil, true
			}
			if count == 0 {
				continue
			}
			start := resolved[i]
			var newEntries []StreamEntry
			for _, candidate := range entry.Stream {
				if candidate.ID.Compare(start) <= 0 {
					continue
				}
				fields := make([][]byte, len(candidate.Fields))
				for j, field := range candidate.Fields {
					fields[j] = copyBytes(field)
				}
				newEntries = append(newEntries, StreamEntry{ID: candidate.ID, Fields: fields})
				if count > 0 && int64(len(newEntries)) >= count {
					break
				}
			}
			if len(newEntries) > 0 {
				results = append(results, streamReadResult{Key: key, Entries: newEntries})
			}
		}
		if len(results) > 0 {
			return results, false
		}

		if timeout == nil {
			return nil, false
		}
		if *timeout > 0 && !time.Now().Before(deadline) {
			return nil, false
		}
		if *timeout == 0 {
			s.cond.Wait()
			continue
		}

		remaining := time.Until(deadline)
		timer := time.AfterFunc(remaining, func() {
			s.mu.Lock()
			s.cond.Broadcast()
			s.mu.Unlock()
		})
		s.cond.Wait()
		timer.Stop()
	}
}
