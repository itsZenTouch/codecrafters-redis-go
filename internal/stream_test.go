package internal

import (
	"fmt"
	"math"
	"sync"
	"testing"
	"time"
)

func mustParseXADDID(t *testing.T, s string) parsedXADDID {
	t.Helper()
	id, err := parseXADDID(s)
	if err != nil {
		t.Fatalf("parseXADDID(%q): %v", s, err)
	}
	return id
}

func TestParseStreamID(t *testing.T) {
	valid := map[string]StreamID{
		"0-0":                    {},
		"0-1":                    {Sequence: 1},
		"1-0":                    {Milliseconds: 1},
		"123-456":                {Milliseconds: 123, Sequence: 456},
		"18446744073709551615-0": {Milliseconds: math.MaxUint64},
		"18446744073709551615-18446744073709551615": {
			Milliseconds: math.MaxUint64, Sequence: math.MaxUint64,
		},
	}
	for input, want := range valid {
		got, err := parseStreamID(input)
		if err != nil {
			t.Errorf("parseStreamID(%q) error: %v", input, err)
			continue
		}
		if got != want {
			t.Errorf("parseStreamID(%q) = %v, want %v", input, got, want)
		}
		if got.String() != input {
			t.Errorf("StreamID.String() = %q, want %q", got.String(), input)
		}
	}

	invalid := []string{
		"", "-", "1-", "-1", "1-2-3", "a-b", "1-a", "a-1",
		"-1-1", "1--1", "18446744073709551616-0", "0-18446744073709551616",
		" 1-2", "1-2 ", "1 -2", "+1-2",
	}
	for _, input := range invalid {
		if _, err := parseStreamID(input); err == nil {
			t.Errorf("parseStreamID(%q) unexpectedly succeeded", input)
		}
	}
}

func TestParseXADDID(t *testing.T) {
	full := mustParseXADDID(t, "*")
	if full.Kind != autoStreamIDFull {
		t.Errorf("parseXADDID(\"*\").Kind = %v, want full", full.Kind)
	}

	partial := mustParseXADDID(t, "123-*")
	if partial.Kind != autoStreamIDPartial || partial.Milliseconds != 123 {
		t.Errorf("parseXADDID(\"123-*\") = %+v, want partial 123", partial)
	}

	explicit := mustParseXADDID(t, "123-4")
	if explicit.Kind != autoStreamIDNone || explicit.ID != (StreamID{123, 4}) {
		t.Errorf("parseXADDID(\"123-4\") = %+v, want explicit 123-4", explicit)
	}

	for _, input := range []string{"123-", "-1-2", "*-1", "1-2-3", "abc", "123-4-5", "-*", "123-*extra", "123-**"} {
		if _, err := parseXADDID(input); err == nil {
			t.Errorf("parseXADDID(%q) unexpectedly succeeded", input)
		}
	}
}

func TestStreamIDCompare(t *testing.T) {
	cases := []struct {
		a, b StreamID
		want int
	}{
		{StreamID{0, 0}, StreamID{0, 0}, 0},
		{StreamID{1, 0}, StreamID{0, 999}, 1},
		{StreamID{0, 999}, StreamID{1, 0}, -1},
		{StreamID{5, 1}, StreamID{5, 2}, -1},
		{StreamID{5, 2}, StreamID{5, 1}, 1},
		{StreamID{math.MaxUint64, math.MaxUint64}, StreamID{math.MaxUint64, 0}, 1},
	}
	for _, c := range cases {
		if got := c.a.Compare(c.b); got != c.want {
			t.Errorf("%v.Compare(%v) = %d, want %d", c.a, c.b, got, c.want)
		}
	}
}

func TestResolvePartialID(t *testing.T) {
	// Milliseconds greater than top: sequence starts at 0.
	id, err := resolvePartialID(200, StreamID{100, 5})
	if err != nil || id != (StreamID{200, 0}) {
		t.Errorf("resolvePartialID(200, 100-5) = %v, %v; want 200-0", id, err)
	}
	// Milliseconds equal to top: sequence increments.
	id, err = resolvePartialID(100, StreamID{100, 5})
	if err != nil || id != (StreamID{100, 6}) {
		t.Errorf("resolvePartialID(100, 100-5) = %v, %v; want 100-6", id, err)
	}
	// Empty stream: top is 0-0, so 0-* resolves to 0-1.
	id, err = resolvePartialID(0, zeroStreamID)
	if err != nil || id != (StreamID{0, 1}) {
		t.Errorf("resolvePartialID(0, 0-0) = %v, %v; want 0-1", id, err)
	}
	// Milliseconds smaller than top: too small.
	if _, err := resolvePartialID(99, StreamID{100, 5}); err != errStreamIDTooSmall {
		t.Errorf("resolvePartialID(99, 100-5) err = %v, want errStreamIDTooSmall", err)
	}
	// Sequence overflow at max.
	if _, err := resolvePartialID(100, StreamID{100, math.MaxUint64}); err != errStreamIDOverflow {
		t.Errorf("resolvePartialID overflow err = %v, want errStreamIDOverflow", err)
	}
}

func TestResolveFullAutoID(t *testing.T) {
	// Now ahead of top: use now, sequence 0.
	if id := resolveFullAutoID(200, StreamID{100, 5}); id != (StreamID{200, 0}) {
		t.Errorf("resolveFullAutoID(200, 100-5) = %v, want 200-0", id)
	}
	// Now behind top (future-dated entry): increment top sequence.
	if id := resolveFullAutoID(50, StreamID{100, 5}); id != (StreamID{100, 6}) {
		t.Errorf("resolveFullAutoID(50, 100-5) = %v, want 100-6", id)
	}
	// Now equal to top milliseconds: increment sequence.
	if id := resolveFullAutoID(100, StreamID{100, 5}); id != (StreamID{100, 6}) {
		t.Errorf("resolveFullAutoID(100, 100-5) = %v, want 100-6", id)
	}
	// Empty stream with clock at 0: 0-1 (must exceed conceptual top 0-0).
	if id := resolveFullAutoID(0, zeroStreamID); id != (StreamID{0, 1}) {
		t.Errorf("resolveFullAutoID(0, 0-0) = %v, want 0-1", id)
	}
	// Sequence overflow bumps milliseconds.
	top := StreamID{Milliseconds: 100, Sequence: math.MaxUint64}
	if id := resolveFullAutoID(0, top); id != (StreamID{101, 0}) {
		t.Errorf("resolveFullAutoID overflow = %v, want 101-0", id)
	}
}

func TestStoreAddStreamEntry(t *testing.T) {
	store := NewStore()

	// Explicit ID on a new key.
	id, code := store.AddStreamEntry("s", mustParseXADDID(t, "100-5"), [][]byte{[]byte("f"), []byte("v")})
	if code != StreamIDOK || id != (StreamID{100, 5}) {
		t.Fatalf("explicit XADD = %v, %v; want 100-5, OK", id, code)
	}
	if store.Type("s") != StreamKind {
		t.Fatalf("Type(s) = %q, want %q", store.Type("s"), StreamKind)
	}

	// Equal and smaller explicit IDs are rejected.
	for _, input := range []string{"100-5", "100-4", "99-999", "0-1"} {
		if _, code := store.AddStreamEntry("s", mustParseXADDID(t, input), [][]byte{[]byte("f"), []byte("v")}); code != StreamIDTooSmall {
			t.Errorf("XADD %s code = %v, want StreamIDTooSmall", input, code)
		}
	}

	// 0-0 on a fresh key is the zero-ID error, not too-small.
	if _, code := store.AddStreamEntry("fresh", mustParseXADDID(t, "0-0"), [][]byte{[]byte("f"), []byte("v")}); code != StreamIDZero {
		t.Errorf("XADD 0-0 code = %v, want StreamIDZero", code)
	}
	if store.Exists("fresh") != 0 {
		t.Error("rejected 0-0 XADD must not create the key")
	}

	// Partial auto IDs resolve against the top entry.
	id, code = store.AddStreamEntry("s", mustParseXADDID(t, "100-*"), [][]byte{[]byte("f2"), []byte("v2")})
	if code != StreamIDOK || id != (StreamID{100, 6}) {
		t.Errorf("partial XADD 100-* = %v, %v; want 100-6, OK", id, code)
	}
	id, code = store.AddStreamEntry("s", mustParseXADDID(t, "101-*"), [][]byte{[]byte("f3"), []byte("v3")})
	if code != StreamIDOK || id != (StreamID{101, 0}) {
		t.Errorf("partial XADD 101-* = %v, %v; want 101-0, OK", id, code)
	}
	if _, code := store.AddStreamEntry("s", mustParseXADDID(t, "100-*"), [][]byte{[]byte("f"), []byte("v")}); code != StreamIDTooSmall {
		t.Errorf("partial XADD with past ms code = %v, want StreamIDTooSmall", code)
	}

	// Fully auto IDs increase change even with an unchanged clock.
	prev := StreamID{}
	for i := 0; i < 3; i++ {
		id, code = store.AddStreamEntry("auto", parsedXADDID{Kind: autoStreamIDFull}, [][]byte{[]byte("f"), []byte("v")})
		if code != StreamIDOK {
			t.Fatalf("full auto XADD code = %v, want OK", code)
		}
		if id.Compare(prev) <= 0 {
			t.Fatalf("full auto IDs not increasing: prev %v, got %v", prev, id)
		}
		prev = id
	}

	// A future explicit top makes the next full auto ID follow it.
	if _, code := store.AddStreamEntry("auto", mustParseXADDID(t, "9999999999999-7"), [][]byte{[]byte("f"), []byte("v")}); code != StreamIDOK {
		t.Fatalf("future explicit XADD code = %v", code)
	}
	id, code = store.AddStreamEntry("auto", parsedXADDID{Kind: autoStreamIDFull}, [][]byte{[]byte("f"), []byte("v")})
	if code != StreamIDOK || id != (StreamID{9999999999999, 8}) {
		t.Errorf("full auto after future top = %v, %v; want 9999999999999-8, OK", id, code)
	}
}

func TestStoreAddStreamEntryWrongTypeAndTTL(t *testing.T) {
	store := NewStore()
	store.Set("str", []byte("value"))
	store.Push("lst", [][]byte{[]byte("elem")}, false)

	for _, key := range []string{"str", "lst"} {
		if _, code := store.AddStreamEntry(key, mustParseXADDID(t, "1-1"), [][]byte{[]byte("f"), []byte("v")}); code != StreamIDWrongType {
			t.Errorf("XADD on %s code = %v, want StreamIDWrongType", key, code)
		}
	}

	// TTL survives appends; after expiry the key behaves as a fresh stream.
	if store.Expire("str", time.Hour) != true {
		t.Fatal("Expire(str) failed")
	}
	if _, code := store.AddStreamEntry("stream", mustParseXADDID(t, "10-0"), [][]byte{[]byte("f"), []byte("v")}); code != StreamIDOK {
		t.Fatalf("XADD code = %v", code)
	}
	if !store.Expire("stream", time.Hour) {
		t.Fatal("Expire(stream) failed")
	}
	before := store.values["stream"].ExpiresAt
	if before.IsZero() {
		t.Fatal("stream ExpiresAt not set")
	}
	if _, code := store.AddStreamEntry("stream", mustParseXADDID(t, "10-1"), [][]byte{[]byte("f"), []byte("v")}); code != StreamIDOK {
		t.Fatalf("second XADD code = %v", code)
	}
	if after := store.values["stream"].ExpiresAt; !after.Equal(before) {
		t.Errorf("TTL changed by XADD: before %v, after %v", before, after)
	}

	// Expired stream: a previously-too-small explicit ID now works because
	// the key is purged and treated as empty.
	store.Expire("stream", -time.Second)
	id, code := store.AddStreamEntry("stream", mustParseXADDID(t, "5-0"), [][]byte{[]byte("f"), []byte("v")})
	if code != StreamIDOK || id != (StreamID{5, 0}) {
		t.Errorf("XADD after expiry = %v, %v; want 5-0, OK", id, code)
	}
	if store.Type("stream") != StreamKind {
		t.Errorf("Type after expiry-recreate = %q", store.Type("stream"))
	}
}

func TestStoreAddStreamEntryCopiesFields(t *testing.T) {
	store := NewStore()
	fields := [][]byte{[]byte("field"), []byte("value")}
	if _, code := store.AddStreamEntry("s", mustParseXADDID(t, "1-1"), fields); code != StreamIDOK {
		t.Fatalf("XADD code = %v", code)
	}
	// Mutating the caller's slices must not affect stored data.
	fields[0][0] = 'X'
	fields[1][0] = 'Y'
	stored := store.values["s"].Stream[0].Fields
	if string(stored[0]) != "field" || string(stored[1]) != "value" {
		t.Errorf("stored fields = %q %q, want field/value", stored[0], stored[1])
	}
}

func TestStoreAddStreamEntryConcurrent(t *testing.T) {
	store := NewStore()
	const workers = 8
	const perWorker = 100

	var wg sync.WaitGroup
	ids := make(chan StreamID, workers*perWorker)
	for w := 0; w < workers; w++ {
		wg.Add(1)
		go func(n int) {
			defer wg.Done()
			for i := 0; i < perWorker; i++ {
				id, code := store.AddStreamEntry("s", parsedXADDID{Kind: autoStreamIDFull}, [][]byte{
					[]byte(fmt.Sprintf("f%d", n)), []byte("v"),
				})
				if code != StreamIDOK {
					t.Errorf("concurrent XADD code = %v", code)
					return
				}
				ids <- id
			}
		}(w)
	}
	wg.Wait()
	close(ids)

	seen := make(map[StreamID]bool)
	for id := range ids {
		if seen[id] {
			t.Errorf("duplicate auto ID %v under concurrency", id)
		}
		seen[id] = true
	}
	if len(seen) != workers*perWorker {
		t.Fatalf("got %d unique IDs, want %d", len(seen), workers*perWorker)
	}
	store.mu.Lock()
	stream := store.values["s"].Stream
	store.mu.Unlock()
	if len(stream) != workers*perWorker {
		t.Fatalf("stream length = %d, want %d", len(stream), workers*perWorker)
	}
	for i := 1; i < len(stream); i++ {
		if stream[i].ID.Compare(stream[i-1].ID) <= 0 {
			t.Fatalf("stream not strictly increasing at %d: %v after %v", i, stream[i].ID, stream[i-1].ID)
		}
	}
}
