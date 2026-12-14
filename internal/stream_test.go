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

func TestParseStreamRangeID(t *testing.T) {
	// "-" is the smallest possible ID, "+" the largest.
	if id, err := parseStreamRangeID("-", true); err != nil || id != zeroStreamID {
		t.Errorf("parseStreamRangeID(\"-\", true) = %v, %v; want 0-0", id, err)
	}
	if id, err := parseStreamRangeID("+", false); err != nil || id != maxStreamID {
		t.Errorf("parseStreamRangeID(\"+\", false) = %v, %v; want %v", id, err, maxStreamID)
	}
	// Explicit IDs parse as-is, independent of bound position.
	if id, err := parseStreamRangeID("123-4", true); err != nil || id != (StreamID{123, 4}) {
		t.Errorf("parseStreamRangeID(\"123-4\") = %v, %v; want 123-4", id, err)
	}
	// Bare milliseconds: start bound gets sequence 0, end bound max sequence.
	if id, _ := parseStreamRangeID("123", true); id != (StreamID{123, 0}) {
		t.Errorf("bare start = %v, want 123-0", id)
	}
	if id, _ := parseStreamRangeID("123", false); id != (StreamID{123, math.MaxUint64}) {
		t.Errorf("bare end = %v, want 123-%d", id, uint64(math.MaxUint64))
	}
	for _, input := range []string{"", "abc", "1-2-3", "-1-2", "18446744073709551616", "1-*", "*-1", "1.5-2"} {
		if _, err := parseStreamRangeID(input, true); err == nil {
			t.Errorf("parseStreamRangeID(%q) unexpectedly succeeded", input)
		}
	}
}

// seedStream adds three temperature entries plus one multi-field entry.
func seedStream(t *testing.T, store *Store, key string) {
	t.Helper()
	entries := []struct {
		id     string
		fields []string
	}{
		{"1-0", []string{"temperature", "20"}},
		{"2-0", []string{"temperature", "25", "humidity", "60"}},
		{"3-0", []string{"temperature", "30"}},
	}
	for _, e := range entries {
		fields := make([][]byte, len(e.fields))
		for i, f := range e.fields {
			fields[i] = []byte(f)
		}
		if _, code := store.AddStreamEntry(key, mustParseXADDID(t, e.id), fields); code != StreamIDOK {
			t.Fatalf("seed XADD %s code = %v", e.id, code)
		}
	}
}

func idsOf(entries []StreamEntry) []string {
	out := make([]string, len(entries))
	for i, e := range entries {
		out[i] = e.ID.String()
	}
	return out
}

func TestStoreRangeStream(t *testing.T) {
	store := NewStore()
	seedStream(t, store, "mystream")

	// Full range.
	entries, wrongType := store.RangeStream("mystream", zeroStreamID, maxStreamID, -1)
	if wrongType {
		t.Fatal("RangeStream wrongType = true, want false")
	}
	if got := idsOf(entries); len(got) != 3 || got[0] != "1-0" || got[1] != "2-0" || got[2] != "3-0" {
		t.Fatalf("full range IDs = %v", got)
	}
	// Multi-field entry keeps order and duplicates intact.
	if len(entries[1].Fields) != 4 || string(entries[1].Fields[2]) != "humidity" || string(entries[1].Fields[3]) != "60" {
		t.Fatalf("entry 2-0 fields = %q, want [temperature 25 humidity 60]", entries[1].Fields)
	}

	// Inclusive bounds.
	entries, _ = store.RangeStream("mystream", StreamID{1, 0}, StreamID{2, 0}, -1)
	if got := idsOf(entries); len(got) != 2 || got[0] != "1-0" || got[1] != "2-0" {
		t.Errorf("inclusive range IDs = %v, want [1-0 2-0]", got)
	}

	// Start == end.
	entries, _ = store.RangeStream("mystream", StreamID{2, 0}, StreamID{2, 0}, -1)
	if got := idsOf(entries); len(got) != 1 || got[0] != "2-0" {
		t.Errorf("start==end IDs = %v, want [2-0]", got)
	}

	// Start > end: empty, no panic.
	entries, _ = store.RangeStream("mystream", StreamID{3, 0}, StreamID{1, 0}, -1)
	if len(entries) != 0 {
		t.Errorf("start>end IDs = %v, want empty", idsOf(entries))
	}

	// Range with no matching entries.
	entries, _ = store.RangeStream("mystream", StreamID{4, 0}, maxStreamID, -1)
	if len(entries) != 0 {
		t.Errorf("no-match range IDs = %v, want empty", idsOf(entries))
	}

	// COUNT caps the result; a negative count means unlimited, zero means none.
	entries, _ = store.RangeStream("mystream", zeroStreamID, maxStreamID, 2)
	if got := idsOf(entries); len(got) != 2 || got[1] != "2-0" {
		t.Errorf("COUNT 2 IDs = %v, want [1-0 2-0]", got)
	}
	entries, _ = store.RangeStream("mystream", zeroStreamID, maxStreamID, -1)
	if len(entries) != 3 {
		t.Errorf("COUNT -1 (unlimited) len = %d, want 3", len(entries))
	}
	entries, _ = store.RangeStream("mystream", zeroStreamID, maxStreamID, 0)
	if len(entries) != 0 {
		t.Errorf("COUNT 0 len = %d, want 0", len(entries))
	}

	// Reading must not mutate the stream, and returned entries are deep copies.
	// Re-fetch a non-empty range first: the COUNT 0 check above overwrote
	// entries with an empty slice, so entries[0] would panic here.
	entries, _ = store.RangeStream("mystream", zeroStreamID, maxStreamID, -1)
	if len(entries) == 0 {
		t.Fatal("RangeStream for deep-copy check returned no entries")
	}
	entries[0].Fields[1][0] = '9'
	stored := store.values["mystream"].Stream[0].Fields[1]
	if string(stored) != "20" {
		t.Errorf("mutation leaked into stored stream: field = %q, want 20", stored)
	}

	// Missing key: empty, not wrong type.
	entries, wrongType = store.RangeStream("unknown", zeroStreamID, maxStreamID, -1)
	if wrongType || len(entries) != 0 || entries == nil {
		t.Errorf("missing key = (%v, %v), want ([], false)", entries, wrongType)
	}
}

func TestStoreRangeStreamWrongTypeAndExpiry(t *testing.T) {
	store := NewStore()
	store.Set("str", []byte("v"))
	store.Push("lst", [][]byte{[]byte("e")}, false)

	for _, key := range []string{"str", "lst"} {
		if _, wrongType := store.RangeStream(key, zeroStreamID, maxStreamID, -1); !wrongType {
			t.Errorf("RangeStream(%s) wrongType = false, want true", key)
		}
	}

	seedStream(t, store, "exp")
	store.Expire("exp", -time.Second)
	entries, wrongType := store.RangeStream("exp", zeroStreamID, maxStreamID, -1)
	if wrongType || len(entries) != 0 {
		t.Errorf("expired stream = (%v, %v), want ([], false)", idsOf(entries), wrongType)
	}
}

func execCmd(t *testing.T, d *Dispatcher, args ...string) RESP {
	t.Helper()
	elements := make([][]byte, len(args))
	for i, a := range args {
		elements[i] = []byte(a)
	}
	req := bulkArray(elements)
	return d.Execute(req)
}

func decodeErr(t *testing.T, r RESP) string {
	t.Helper()
	if r.Type != Error {
		t.Fatalf("expected error reply, got %+v", r)
	}
	return string(r.Data)
}

func TestHandleXRange(t *testing.T) {
	store := NewStore()
	d := NewDispatcherWithStore(store)
	seedStream(t, store, "mystream")
	store.Push("alist", [][]byte{[]byte("x")}, false)

	// Normal full range via "-" "+": verify exact nested RESP bytes.
	resp := execCmd(t, d, "XRANGE", "mystream", "-", "+")
	encoded, err := EncodeRESP(resp)
	if err != nil {
		t.Fatalf("EncodeRESP: %v", err)
	}
	want := "*3\r\n" +
		"*2\r\n$3\r\n1-0\r\n*2\r\n$11\r\ntemperature\r\n$2\r\n20\r\n" +
		"*2\r\n$3\r\n2-0\r\n*4\r\n$11\r\ntemperature\r\n$2\r\n25\r\n$8\r\nhumidity\r\n$2\r\n60\r\n" +
		"*2\r\n$3\r\n3-0\r\n*2\r\n$11\r\ntemperature\r\n$2\r\n30\r\n"
	if string(encoded) != want {
		t.Errorf("XRANGE - + bytes =\n%q\nwant:\n%q", encoded, want)
	}

	// Explicit inclusive range.
	resp = execCmd(t, d, "XRANGE", "mystream", "1-0", "2-0")
	encoded, _ = EncodeRESP(resp)
	if !contains(string(encoded), "2-0") || contains(string(encoded), "3-0") {
		t.Errorf("XRANGE 1-0 2-0 = %q, want only 1-0 and 2-0", encoded)
	}

	// COUNT limits results.
	resp = execCmd(t, d, "XRANGE", "mystream", "-", "+", "COUNT", "1")
	encoded, _ = EncodeRESP(resp)
	if string(encoded) != "*1\r\n*2\r\n$3\r\n1-0\r\n*2\r\n$11\r\ntemperature\r\n$2\r\n20\r\n" {
		t.Errorf("XRANGE COUNT 1 = %q", encoded)
	}

	// Empty range, missing key: "*0\r\n".
	for _, args := range [][]string{
		{"XRANGE", "mystream", "4-0", "+"},
		{"XRANGE", "unknown", "-", "+"},
		{"XRANGE", "mystream", "3-0", "1-0"},
		{"XRANGE", "mystream", "-", "+", "COUNT", "0"},
	} {
		encoded, _ = EncodeRESP(execCmd(t, d, args...))
		if string(encoded) != "*0\r\n" {
			t.Errorf("%v = %q, want %q", args, encoded, "*0\r\n")
		}
	}

	// Wrong type (list key).
	if msg := decodeErr(t, execCmd(t, d, "XRANGE", "alist", "-", "+")); msg != "WRONGTYPE Operation against a key holding the wrong kind of value" {
		t.Errorf("XRANGE on list error = %q", msg)
	}

	// Invalid arguments.
	cases := []struct {
		args []string
		want string
	}{
		{[]string{"XRANGE", "mystream", "-"}, "ERR wrong number of arguments for 'xrange' command"},
		{[]string{"XRANGE", "mystream", "-", "+", "COUNT"}, "ERR wrong number of arguments for 'xrange' command"},
		{[]string{"XRANGE", "mystream", "-", "+", "FOO", "1"}, "ERR syntax error"},
		{[]string{"XRANGE", "mystream", "bogus", "+"}, "ERR Invalid stream ID specified as stream command argument"},
		{[]string{"XRANGE", "mystream", "-", "bogus"}, "ERR Invalid stream ID specified as stream command argument"},
		{[]string{"XRANGE", "mystream", "-", "+", "COUNT", "abc"}, "ERR value is not an integer or out of range"},
		{[]string{"XRANGE", "mystream", "-", "+", "COUNT", "-1"}, "ERR COUNT must be greater than 0"},
	}
	for _, c := range cases {
		if msg := decodeErr(t, execCmd(t, d, c.args...)); msg != c.want {
			t.Errorf("%v error = %q, want %q", c.args, msg, c.want)
		}
	}
}

func contains(s, sub string) bool {
	return len(s) >= len(sub) && (func() bool {
		for i := 0; i+len(sub) <= len(s); i++ {
			if s[i:i+len(sub)] == sub {
				return true
			}
		}
		return false
	})()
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

func TestParseStreamXReadID(t *testing.T) {
	// "$" is reported separately for Store-side resolution.
	id, isDollar, err := parseStreamXReadID("$")
	if err != nil || !isDollar {
		t.Errorf("parseStreamXReadID(\"$\") = %v, %v, %v; want _, true, nil", id, isDollar, err)
	}
	// Explicit IDs pass through.
	if id, isDollar, err := parseStreamXReadID("123-4"); err != nil || isDollar || id != (StreamID{123, 4}) {
		t.Errorf("parseStreamXReadID(\"123-4\") = %v, %v, %v; want 123-4, false, nil", id, isDollar, err)
	}
	// "0" and "0-0" both mean "from the beginning".
	for _, s := range []string{"0", "0-0"} {
		if id, isDollar, err := parseStreamXReadID(s); err != nil || isDollar || id != zeroStreamID {
			t.Errorf("parseStreamXReadID(%q) = %v, %v, %v; want 0-0, false, nil", s, id, isDollar, err)
		}
	}
	// Bare milliseconds get sequence 0.
	if id, _, err := parseStreamXReadID("123"); err != nil || id != (StreamID{123, 0}) {
		t.Errorf("parseStreamXReadID(\"123\") = %v, %v; want 123-0", id, err)
	}
	for _, s := range []string{"", "-", "+", "abc", "1-2-3", "-1-2", "*-1", "18446744073709551616"} {
		if _, _, err := parseStreamXReadID(s); err == nil {
			t.Errorf("parseStreamXReadID(%q) unexpectedly succeeded", s)
		}
	}
}

func TestStoreReadStreams(t *testing.T) {
	store := NewStore()
	seedStream(t, store, "mystream")
	seedStream(t, store, "other")

	// Single stream, exclusive start: entries strictly after 1-0.
	results, wrongType := store.ReadStreams(
		[]string{"mystream"}, []StreamID{{1, 0}}, []bool{false}, -1, nil)
	if wrongType || len(results) != 1 || results[0].Key != "mystream" {
		t.Fatalf("single read = %+v, wrongType=%v", results, wrongType)
	}
	if got := idsOf(results[0].Entries); len(got) != 2 || got[0] != "2-0" || got[1] != "3-0" {
		t.Errorf("single read IDs = %v, want [2-0 3-0] (exclusive)", got)
	}

	// XREAD is non-destructive: reading again yields the same entries.
	again, _ := store.ReadStreams([]string{"mystream"}, []StreamID{{1, 0}}, []bool{false}, -1, nil)
	if len(again) != 1 || len(again[0].Entries) != 2 {
		t.Errorf("second read = %+v, want same 2 entries", again)
	}

	// Start at top: nothing new.
	results, _ = store.ReadStreams([]string{"mystream"}, []StreamID{{3, 0}}, []bool{false}, -1, nil)
	if len(results) != 0 {
		t.Errorf("read at top = %+v, want empty", results)
	}

	// Multiple streams: only streams with new entries appear, in request order.
	results, _ = store.ReadStreams(
		[]string{"other", "mystream", "missing"},
		[]StreamID{{3, 0}, {0, 0}, {0, 0}},
		[]bool{false, false, false}, -1, nil)
	if len(results) != 1 || results[0].Key != "mystream" || len(results[0].Entries) != 3 {
		t.Errorf("multi read = %+v, want only mystream with 3 entries", results)
	}

	// COUNT caps entries per stream.
	results, _ = store.ReadStreams([]string{"mystream"}, []StreamID{{0, 0}}, []bool{false}, 1, nil)
	if len(results) != 1 || len(results[0].Entries) != 1 || results[0].Entries[0].ID.String() != "1-0" {
		t.Errorf("COUNT 1 read = %+v, want only 1-0", results)
	}

	// COUNT 0 (via the handler) means no entries; here negative = unlimited.
	results, _ = store.ReadStreams([]string{"mystream"}, []StreamID{{0, 0}}, []bool{false}, 0, nil)
	if len(results) != 0 {
		t.Errorf("COUNT 0 read = %+v, want empty", results)
	}

	// "$" resolves to the current top: existing entries are excluded.
	results, _ = store.ReadStreams([]string{"mystream"}, []StreamID{}, []bool{true}, -1, nil)
	if len(results) != 0 {
		t.Errorf("$ read on populated stream = %+v, want empty", results)
	}

	// "$" on a missing stream behaves as 0-0, so a non-blocking read is empty
	// (covered again by blocking tests below).
	results, _ = store.ReadStreams([]string{"nope"}, []StreamID{}, []bool{true}, -1, nil)
	if len(results) != 0 {
		t.Errorf("$ read on missing stream = %+v, want empty", results)
	}

	// Deep copies: mutating results must not corrupt the stored stream.
	results, _ = store.ReadStreams([]string{"mystream"}, []StreamID{{0, 0}}, []bool{false}, -1, nil)
	results[0].Entries[0].Fields[1][0] = '9'
	if stored := store.values["mystream"].Stream[0].Fields[1]; string(stored) != "20" {
		t.Errorf("mutation leaked: stored field = %q, want 20", stored)
	}

	// WRONGTYPE for non-stream keys (immediate, even when blocking).
	store.Set("str", []byte("v"))
	store.Push("lst", [][]byte{[]byte("e")}, false)
	zero := time.Duration(0)
	for _, key := range []string{"str", "lst"} {
		if _, wrongType := store.ReadStreams([]string{key}, []StreamID{{0, 0}}, []bool{false}, -1, &zero); !wrongType {
			t.Errorf("ReadStreams(%s) wrongType = false, want true", key)
		}
		if _, wrongType := store.ReadStreams([]string{key}, []StreamID{{0, 0}}, []bool{false}, -1, nil); !wrongType {
			t.Errorf("ReadStreams(%s, non-blocking) wrongType = false, want true", key)
		}
	}

	// Expired stream is treated as missing.
	seedStream(t, store, "exp")
	store.Expire("exp", -time.Second)
	results, wrongType = store.ReadStreams([]string{"exp"}, []StreamID{{0, 0}}, []bool{false}, -1, nil)
	if wrongType || len(results) != 0 {
		t.Errorf("expired stream read = (%+v, %v), want empty", results, wrongType)
	}
}

func TestStoreReadStreamsBlocking(t *testing.T) {
	// BLOCK with timeout, data arrives before deadline.
	t.Run("block with timeout gets data", func(t *testing.T) {
		store := NewStore()
		timeout := 5 * time.Second
		done := make(chan []streamReadResult, 1)
		go func() {
			results, _ := store.ReadStreams([]string{"s"}, []StreamID{{0, 0}}, []bool{false}, -1, &timeout)
			done <- results
		}()
		time.Sleep(50 * time.Millisecond)
		if _, code := store.AddStreamEntry("s", mustParseXADDID(t, "1-0"), [][]byte{[]byte("f"), []byte("v")}); code != StreamIDOK {
			t.Fatalf("XADD code = %v", code)
		}
		results := <-done
		if len(results) != 1 || len(results[0].Entries) != 1 || results[0].Entries[0].ID.String() != "1-0" {
			t.Fatalf("blocking read = %+v, want one entry 1-0", results)
		}
	})

	// BLOCK with timeout expires with no data.
	t.Run("block timeout returns empty", func(t *testing.T) {
		store := NewStore()
		timeout := 80 * time.Millisecond
		start := time.Now()
		results, wrongType := store.ReadStreams([]string{"s"}, []StreamID{{0, 0}}, []bool{false}, -1, &timeout)
		if wrongType || len(results) != 0 {
			t.Fatalf("timeout read = (%+v, %v), want empty", results, wrongType)
		}
		if elapsed := time.Since(start); elapsed < 70*time.Millisecond {
			t.Errorf("returned too early after %v, want ~80ms block", elapsed)
		}
	})

	// BLOCK 0 waits indefinitely until data arrives.
	t.Run("block zero waits for data", func(t *testing.T) {
		store := NewStore()
		timeout := time.Duration(0)
		done := make(chan []streamReadResult, 1)
		go func() {
			results, _ := store.ReadStreams([]string{"s"}, []StreamID{{0, 0}}, []bool{false}, -1, &timeout)
			done <- results
		}()
		select {
		case <-done:
			t.Fatal("BLOCK 0 returned before any data arrived")
		case <-time.After(80 * time.Millisecond):
		}
		if _, code := store.AddStreamEntry("s", mustParseXADDID(t, "7-0"), [][]byte{[]byte("f"), []byte("v")}); code != StreamIDOK {
			t.Fatalf("XADD code = %v", code)
		}
		select {
		case results := <-done:
			if len(results) != 1 || results[0].Entries[0].ID.String() != "7-0" {
				t.Fatalf("BLOCK 0 read = %+v, want 7-0", results)
			}
		case <-time.After(2 * time.Second):
			t.Fatal("BLOCK 0 did not wake after XADD")
		}
	})

	// "$" with BLOCK: pre-existing entries are excluded, only the entry
	// added after the read started is delivered.
	t.Run("dollar excludes existing, delivers new", func(t *testing.T) {
		store := NewStore()
		seedStream(t, store, "s")
		timeout := 5 * time.Second
		done := make(chan []streamReadResult, 1)
		go func() {
			results, _ := store.ReadStreams([]string{"s"}, []StreamID{}, []bool{true}, -1, &timeout)
			done <- results
		}()
		time.Sleep(50 * time.Millisecond)
		if _, code := store.AddStreamEntry("s", mustParseXADDID(t, "4-0"), [][]byte{[]byte("temperature"), []byte("35")}); code != StreamIDOK {
			t.Fatalf("XADD code = %v", code)
		}
		results := <-done
		if len(results) != 1 || len(results[0].Entries) != 1 || results[0].Entries[0].ID.String() != "4-0" {
			t.Fatalf("$ blocking read = %+v, want only 4-0", results)
		}
	})

	// "$" on a not-yet-existing stream: resolves to 0-0, later XADD delivered.
	t.Run("dollar on missing stream", func(t *testing.T) {
		store := NewStore()
		timeout := 5 * time.Second
		done := make(chan []streamReadResult, 1)
		go func() {
			results, _ := store.ReadStreams([]string{"later"}, []StreamID{}, []bool{true}, -1, &timeout)
			done <- results
		}()
		time.Sleep(50 * time.Millisecond)
		if _, code := store.AddStreamEntry("later", mustParseXADDID(t, "1-0"), [][]byte{[]byte("f"), []byte("v")}); code != StreamIDOK {
			t.Fatalf("XADD code = %v", code)
		}
		results := <-done
		if len(results) != 1 || results[0].Key != "later" || results[0].Entries[0].ID.String() != "1-0" {
			t.Fatalf("$ missing-stream read = %+v, want later/1-0", results)
		}
	})
}

func TestHandleXRead(t *testing.T) {
	store := NewStore()
	d := NewDispatcherWithStore(store)
	seedStream(t, store, "mystream")
	seedStream(t, store, "other")
	store.Push("alist", [][]byte{[]byte("x")}, false)

	// Single stream from the beginning: exact nested RESP bytes.
	resp := execCmd(t, d, "XREAD", "STREAMS", "mystream", "0")
	encoded, err := EncodeRESP(resp)
	if err != nil {
		t.Fatalf("EncodeRESP: %v", err)
	}
	want := "*1\r\n*2\r\n$8\r\nmystream\r\n*3\r\n" +
		"*2\r\n$3\r\n1-0\r\n*2\r\n$11\r\ntemperature\r\n$2\r\n20\r\n" +
		"*2\r\n$3\r\n2-0\r\n*4\r\n$11\r\ntemperature\r\n$2\r\n25\r\n$8\r\nhumidity\r\n$2\r\n60\r\n" +
		"*2\r\n$3\r\n3-0\r\n*2\r\n$11\r\ntemperature\r\n$2\r\n30\r\n"
	if string(encoded) != want {
		t.Errorf("XREAD single bytes =\n%q\nwant:\n%q", encoded, want)
	}

	// Exclusive start ID.
	resp = execCmd(t, d, "XREAD", "STREAMS", "mystream", "1-0")
	encoded, _ = EncodeRESP(resp)
	if contains(string(encoded), "$3\r\n1-0\r\n") || !contains(string(encoded), "2-0") {
		t.Errorf("XREAD STREAMS mystream 1-0 = %q, want entries after 1-0 only", encoded)
	}

	// Multiple streams; key/id pairs are positional (mystream<-3-0 yields
	// nothing, other<-2-0 yields 3-0), so only "other" appears.
	resp = execCmd(t, d, "XREAD", "STREAMS", "mystream", "other", "3-0", "2-0")
	encoded, _ = EncodeRESP(resp)
	if !contains(string(encoded), "$5\r\nother\r\n") || !contains(string(encoded), "$3\r\n3-0\r\n") || contains(string(encoded), "mystream") {
		t.Errorf("XREAD multi = %q, want only other entry 3-0", encoded)
	}

	// COUNT option.
	resp = execCmd(t, d, "XREAD", "COUNT", "1", "STREAMS", "mystream", "0")
	encoded, _ = EncodeRESP(resp)
	if !contains(string(encoded), "1-0") || contains(string(encoded), "2-0") {
		t.Errorf("XREAD COUNT 1 = %q, want only 1-0", encoded)
	}

	// Non-blocking with nothing new -> null array.
	for _, args := range [][]string{
		{"XREAD", "STREAMS", "mystream", "3-0"},
		{"XREAD", "STREAMS", "unknown", "0"},
		{"XREAD", "STREAMS", "mystream", "$"},
		{"XREAD", "COUNT", "0", "STREAMS", "mystream", "0"},
	} {
		encoded, _ = EncodeRESP(execCmd(t, d, args...))
		if string(encoded) != "*-1\r\n" {
			t.Errorf("%v = %q, want %q", args, encoded, "*-1\r\n")
		}
	}

	// BLOCK with a short timeout and no data -> null array, after waiting.
	start := time.Now()
	encoded, _ = EncodeRESP(execCmd(t, d, "XREAD", "BLOCK", "80", "STREAMS", "mystream", "$"))
	if string(encoded) != "*-1\r\n" {
		t.Errorf("XREAD BLOCK 80 no data = %q, want *-1", encoded)
	}
	if time.Since(start) < 70*time.Millisecond {
		t.Error("XREAD BLOCK 80 returned without blocking")
	}

	// BLOCK that receives data via a concurrent XADD.
	done := make(chan RESP, 1)
	go func() {
		done <- execCmd(t, d, "XREAD", "BLOCK", "5000", "STREAMS", "mystream", "$")
	}()
	time.Sleep(50 * time.Millisecond)
	if _, code := store.AddStreamEntry("mystream", mustParseXADDID(t, "4-0"), [][]byte{[]byte("temperature"), []byte("35")}); code != StreamIDOK {
		t.Fatalf("XADD code = %v", code)
	}
	select {
	case resp := <-done:
		encoded, _ = EncodeRESP(resp)
		if !contains(string(encoded), "4-0") || contains(string(encoded), "1-0") {
			t.Errorf("XREAD BLOCK $ result = %q, want only 4-0", encoded)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("XREAD BLOCK did not wake after XADD")
	}

	// WRONGTYPE on a list key.
	if msg := decodeErr(t, execCmd(t, d, "XREAD", "STREAMS", "alist", "0")); msg != "WRONGTYPE Operation against a key holding the wrong kind of value" {
		t.Errorf("XREAD on list error = %q", msg)
	}

	// Argument / ID errors.
	cases := []struct {
		args []string
		want string
	}{
		{[]string{"XREAD"}, "ERR syntax error"},
		{[]string{"XREAD", "mystream", "0"}, "ERR syntax error"},
		{[]string{"XREAD", "STREAMS"}, "ERR Unbalanced XREAD list of streams: for each stream key an ID must be specified"},
		{[]string{"XREAD", "STREAMS", "mystream"}, "ERR Unbalanced XREAD list of streams: for each stream key an ID must be specified"},
		{[]string{"XREAD", "STREAMS", "a", "b", "0"}, "ERR Unbalanced XREAD list of streams: for each stream key an ID must be specified"},
		{[]string{"XREAD", "STREAMS", "a", "0", "extra"}, "ERR Unbalanced XREAD list of streams: for each stream key an ID must be specified"},
		{[]string{"XREAD", "COUNT", "x", "STREAMS", "a", "0"}, "ERR value is not an integer or out of range"},
		{[]string{"XREAD", "COUNT", "-1", "STREAMS", "a", "0"}, "ERR COUNT must be greater than 0"},
		{[]string{"XREAD", "BLOCK", "x", "STREAMS", "a", "0"}, "ERR value is not an integer or out of range"},
		{[]string{"XREAD", "BLOCK", "-5", "STREAMS", "a", "0"}, "ERR value is not an integer or out of range"},
		{[]string{"XREAD", "COUNT"}, "ERR syntax error"},
		{[]string{"XREAD", "FOO", "1", "STREAMS", "a", "0"}, "ERR syntax error"},
		{[]string{"XREAD", "STREAMS", "a", "bogus"}, "ERR Invalid stream ID specified as stream command argument"},
		{[]string{"XREAD", "STREAMS", "a", "-"}, "ERR Invalid stream ID specified as stream command argument"},
		{[]string{"XREAD", "STREAMS", "a", "+"}, "ERR Invalid stream ID specified as stream command argument"},
	}
	for _, c := range cases {
		if msg := decodeErr(t, execCmd(t, d, c.args...)); msg != c.want {
			t.Errorf("%v error = %q, want %q", c.args, msg, c.want)
		}
	}
}
