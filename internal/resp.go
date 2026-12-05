package internal

import (
	"errors"
	"strconv"
)

type Type byte

const (
	Integer = ':'
	String  = '+'
	Bulk    = '$'
	Array   = '*'
	Error   = '-'
)

var (
	ErrNeedMore = errors.New("resp: incomplete data")
	ErrProtocol = errors.New("resp: protocol error")
	ErrTooLarge = errors.New("resp: message too large")
)

const (
	MaxBulkLength  = 64 * 1024 * 1024
	MaxArrayLength = 1_000_000
	MaxDepth       = 128
)

type RESP struct {
	Type  Type
	Raw   []byte
	Data  []byte
	Count int
}

// ForEach iterates over Array elements.
func (r RESP) ForEach(iter func(resp RESP) bool) {
	if r.Type != Array || r.Count <= 0 {
		return
	}

	data := r.Data

	for i := 0; i < r.Count; i++ {
		n, resp, err := ParseRESP(data)
		if err != nil {
			return
		}

		if !iter(resp) {
			return
		}

		data = data[n:]
	}
}

// ReadNextRESP preserves compatibility with the original API.
// A return value of zero means incomplete or invalid input.
// Use ParseRESP when the distinction matters.
func ReadNextRESP(b []byte) (n int, resp RESP) {
	n, resp, err := ParseRESP(b)
	if err != nil {
		return 0, RESP{}
	}

	return n, resp
}

// ParseRESP parses exactly one RESP value from the beginning
// of b. Additional bytes are left for the caller.
func ParseRESP(b []byte) (n int, resp RESP, err error) {
	return parseRESP(b, 0)
}

func parseRESP(b []byte, depth int) (n int, resp RESP, err error) {
	if depth > MaxDepth {
		return 0, RESP{}, ErrProtocol
	}

	if len(b) == 0 {
		return 0, RESP{}, ErrNeedMore
	}

	resp = RESP{
		Type: Type(b[0]),
	}

	switch resp.Type {
	case String, Error, Integer, Bulk, Array:
	default:
		return 0, RESP{}, ErrProtocol
	}

	lineEnd := -1

	for i := range len(b) {
		if b[i] == '\n' {
			if i == 1 || b[i-1] != '\r' {
				return 0, RESP{}, ErrProtocol
			}

			lineEnd = i - 1
			break
		}

		if b[i] == '\r' && i+1 < len(b) && b[i+1] != '\n' {
			return 0, RESP{}, ErrProtocol
		}
	}

	if lineEnd == -1 {
		return 0, RESP{}, ErrNeedMore
	}

	header := b[1:lineEnd]
	bodyStart := lineEnd + 2

	switch resp.Type {
	case String, Error:
		resp.Data = header
		resp.Raw = b[:bodyStart]
		return bodyStart, resp, nil

	case Integer:
		if !validInteger(header) {
			return 0, RESP{}, ErrProtocol
		}

		resp.Data = header
		resp.Raw = b[:bodyStart]
		return bodyStart, resp, nil

	case Bulk:
		length, err := parseLength(header)
		if err != nil {
			return 0, RESP{}, err
		}

		// Null Bulk String: $-1\r\n
		if length == -1 {
			resp.Data = nil
			resp.Count = -1
			resp.Raw = b[:bodyStart]
			return bodyStart, resp, nil
		}

		if length > MaxBulkLength {
			return 0, RESP{}, ErrTooLarge
		}

		total := bodyStart + length + 2

		if len(b) < total {
			return 0, RESP{}, ErrNeedMore
		}

		if b[total-2] != '\r' || b[total-1] != '\n' {
			return 0, RESP{}, ErrProtocol
		}

		resp.Data = b[bodyStart : bodyStart+length]
		resp.Raw = b[:total]

		return total, resp, nil

	case Array:
		count, err := parseLength(header)
		if err != nil {
			return 0, RESP{}, err
		}

		// Null Array: *-1\r\n
		if count == -1 {
			resp.Count = -1
			resp.Data = nil
			resp.Raw = b[:bodyStart]
			return bodyStart, resp, nil
		}

		if count > MaxArrayLength {
			return 0, RESP{}, ErrTooLarge
		}

		offset := bodyStart

		for _ = range count {
			n, _, err := parseRESP(b[offset:], depth+1)
			if err != nil {
				return 0, RESP{}, err
			}

			offset += n
		}

		resp.Count = count
		resp.Data = b[bodyStart:offset]
		resp.Raw = b[:offset]

		return offset, resp, nil
	}

	return 0, RESP{}, ErrProtocol
}

func parseLength(b []byte) (int, error) {
	if len(b) == 0 {
		return 0, ErrProtocol
	}

	if b[0] == '-' {
		if len(b) == 2 && b[1] == '1' {
			return -1, nil
		}

		return 0, ErrProtocol
	}

	for _, c := range b {
		if c < '0' || c > '9' {
			return 0, ErrProtocol
		}
	}

	n, err := strconv.Atoi(string(b))
	if err != nil {
		return 0, ErrProtocol
	}

	return n, nil
}

func validInteger(b []byte) bool {
	if len(b) == 0 {
		return false
	}

	start := 0

	if b[0] == '-' {
		start = 1
	}

	if start == len(b) {
		return false
	}

	for i := start; i < len(b); i++ {
		if b[i] < '0' || b[i] > '9' {
			return false
		}
	}

	return true
}

// ArrayElements returns all elements of an Array.
func (r RESP) ArrayElements() ([]RESP, error) {
	if r.Type != Array {
		return nil, ErrProtocol
	}

	if r.Count < 0 {
		return nil, nil
	}

	result := make([]RESP, 0, r.Count)
	data := r.Data

	for i := 0; i < r.Count; i++ {
		n, child, err := ParseRESP(data)
		if err != nil {
			return nil, err
		}

		result = append(result, child)
		data = data[n:]
	}

	return result, nil
}
