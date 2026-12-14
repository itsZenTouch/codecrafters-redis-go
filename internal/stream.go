package internal

import (
	"errors"
	"math"
	"strconv"
	"strings"
)

// StreamEntry is a single entry of a stream: an ID plus alternating
// field/value pairs, stored as a flat slice so field order, duplicate
// fields, and non-UTF-8 data are preserved.
type StreamEntry struct {
	ID     StreamID
	Fields [][]byte
}

// StreamID identifies a stream entry. Comparison is lexicographic:
// milliseconds first, then sequence.
type StreamID struct {
	Milliseconds uint64
	Sequence     uint64
}

// zeroStreamID is the smallest possible ID. It is the conceptual top of an
// empty stream, so every valid XADD entry must be strictly greater than it.
var zeroStreamID = StreamID{}

// errInvalidStreamID reports an ID argument that cannot be parsed as a
// "<milliseconds>-<sequence>" ID (or one of the XADD auto ID forms).
var errInvalidStreamID = errors.New("invalid stream ID")

// parseStreamID parses an explicit "<milliseconds>-<sequence>" ID. It rejects
// negative numbers, missing or extra components, and values that do not fit
// in uint64.
func parseStreamID(s string) (StreamID, error) {
	msPart, seqPart, ok := strings.Cut(s, "-")
	if !ok || strings.Contains(seqPart, "-") {
		return StreamID{}, errInvalidStreamID
	}
	milliseconds, err := parseStreamIDPart(msPart)
	if err != nil {
		return StreamID{}, err
	}
	sequence, err := parseStreamIDPart(seqPart)
	if err != nil {
		return StreamID{}, err
	}
	return StreamID{Milliseconds: milliseconds, Sequence: sequence}, nil
}

// parseStreamIDPart parses one unsigned decimal component. Leading sign,
// spaces, and empty input are rejected (ParseUint rejects them too, but we
// keep the check explicit so "+" or "-1" can never slip through).
func parseStreamIDPart(s string) (uint64, error) {
	if s == "" {
		return 0, errInvalidStreamID
	}
	for i := range len(s) {
		if s[i] < '0' || s[i] > '9' {
			return 0, errInvalidStreamID
		}
	}
	n, err := strconv.ParseUint(s, 10, 64)
	if err != nil {
		return 0, errInvalidStreamID
	}
	return n, nil
}

// String returns the canonical "<milliseconds>-<sequence>" form.
func (id StreamID) String() string {
	return strconv.FormatUint(id.Milliseconds, 10) + "-" + strconv.FormatUint(id.Sequence, 10)
}

// Compare returns -1 if id sorts before other, 0 if they are equal, and +1
// if it sorts after other.
func (id StreamID) Compare(other StreamID) int {
	if id.Milliseconds != other.Milliseconds {
		if id.Milliseconds < other.Milliseconds {
			return -1
		}
		return 1
	}
	switch {
	case id.Sequence < other.Sequence:
		return -1
	case id.Sequence > other.Sequence:
		return 1
	default:
		return 0
	}
}

// autoStreamIDKind classifies the ID argument of an XADD command.
type autoStreamIDKind int

const (
	autoStreamIDNone autoStreamIDKind = iota
	autoStreamIDFull
	autoStreamIDPartial
)

// parsedXADDID is the result of parsing an XADD ID argument. For partial
// auto IDs ("<milliseconds>-*") only Milliseconds is set. ID generation
// against the current stream top happens in the Store, under its lock.
type parsedXADDID struct {
	Kind         autoStreamIDKind
	ID           StreamID // valid for autoStreamIDFull
	Milliseconds uint64   // valid for autoStreamIDPartial
}

// parseXADDID parses the ID argument of XADD: "*", "<milliseconds>-*", or an
// explicit "<milliseconds>-<sequence>". Anything else is invalid.
func parseXADDID(s string) (parsedXADDID, error) {
	if s == "*" {
		return parsedXADDID{Kind: autoStreamIDFull}, nil
	}
	if strings.HasSuffix(s, "-*") {
		milliseconds, err := parseStreamIDPart(strings.TrimSuffix(s, "-*"))
		if err != nil {
			return parsedXADDID{}, err
		}
		return parsedXADDID{Kind: autoStreamIDPartial, Milliseconds: milliseconds}, nil
	}
	id, err := parseStreamID(s)
	if err != nil {
		return parsedXADDID{}, err
	}
	return parsedXADDID{Kind: autoStreamIDNone, ID: id}, nil
}

// maxStreamID is the largest possible ID, used by the "+" XRANGE bound.
var maxStreamID = StreamID{Milliseconds: math.MaxUint64, Sequence: math.MaxUint64}

// parseStreamRangeID parses one XRANGE bound: "-" resolves to the smallest
// possible ID (0-0), "+" to the largest (MaxUint64-MaxUint64), a bare
// "<milliseconds>" to "<milliseconds>-0" for a start bound or
// "<milliseconds>-MaxUint64" for an end bound, and anything else must be an
// explicit "<milliseconds>-<sequence>" ID. This is separate from parseXADDID
// so XADD parsing behavior is unchanged.
func parseStreamRangeID(s string, isStart bool) (StreamID, error) {
	switch s {
	case "-":
		return zeroStreamID, nil
	case "+":
		return maxStreamID, nil
	}
	if !strings.Contains(s, "-") {
		milliseconds, err := parseStreamIDPart(s)
		if err != nil {
			return StreamID{}, err
		}
		sequence := uint64(0)
		if !isStart {
			sequence = math.MaxUint64
		}
		return StreamID{Milliseconds: milliseconds, Sequence: sequence}, nil
	}
	return parseStreamID(s)
}

// parseStreamXReadID parses one XREAD start ID. IDs are exclusive in XREAD,
// so an explicit "<milliseconds>-<sequence>" is used as-is, "$" is reported
// separately (isDollar) for the Store to resolve against the current stream
// top under its lock, and a bare "<milliseconds>" means "<milliseconds>-0".
// Anything else (including "-" and "+") is invalid.
func parseStreamXReadID(s string) (id StreamID, isDollar bool, err error) {
	if s == "$" {
		return StreamID{}, true, nil
	}
	if !strings.Contains(s, "-") {
		milliseconds, err := parseStreamIDPart(s)
		if err != nil {
			return StreamID{}, false, err
		}
		return StreamID{Milliseconds: milliseconds}, false, nil
	}
	id, err = parseStreamID(s)
	if err != nil {
		return StreamID{}, false, err
	}
	return id, false, nil
}

// resolvePartialID resolves a "<milliseconds>-*" ID against the stream's
// current top entry (zeroStreamID for an empty stream). The caller must
// guarantee the result is greater than top; it errors if the sequence would
// overflow.
func resolvePartialID(milliseconds uint64, top StreamID) (StreamID, error) {
	switch {
	case milliseconds > top.Milliseconds:
		return StreamID{Milliseconds: milliseconds}, nil
	case milliseconds == top.Milliseconds:
		if top.Sequence == math.MaxUint64 {
			return StreamID{}, errStreamIDOverflow
		}
		return StreamID{Milliseconds: milliseconds, Sequence: top.Sequence + 1}, nil
	default:
		return StreamID{}, errStreamIDTooSmall
	}
}

// resolveFullAutoID resolves a "*" ID against the stream's current top entry
// (zeroStreamID for an empty stream) and the current time in milliseconds.
// The result is always greater than top, so it never errors.
func resolveFullAutoID(nowMilliseconds uint64, top StreamID) StreamID {
	if nowMilliseconds > top.Milliseconds {
		return StreamID{Milliseconds: nowMilliseconds}
	}
	if top.Sequence == math.MaxUint64 {
		return StreamID{Milliseconds: top.Milliseconds + 1}
	}
	return StreamID{Milliseconds: top.Milliseconds, Sequence: top.Sequence + 1}
}
