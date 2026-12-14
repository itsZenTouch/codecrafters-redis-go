package internal

import (
	"math"
	"strconv"
	"strings"
	"time"
)

type CommandHandler func(args [][]byte) RESP

type Dispatcher struct {
	commands map[string]CommandHandler
	store    *Store
}

func NewDispatcher() *Dispatcher {
	return NewDispatcherWithStore(NewStore())
}

func NewDispatcherWithStore(store *Store) *Dispatcher {
	if store == nil {
		store = NewStore()
	}

	d := &Dispatcher{
		commands: make(map[string]CommandHandler),
		store:    store,
	}

	// Existing commands
	d.Register("PING", handlePing)
	d.Register("ECHO", handleEcho)

	// Key-value commands
	d.Register("SET", func(args [][]byte) RESP {
		return handleSet(store, args)
	})

	d.Register("GET", func(args [][]byte) RESP {
		return handleGet(store, args)
	})

	d.Register("DEL", func(args [][]byte) RESP {
		return handleDel(store, args)
	})

	d.Register("EXISTS", func(args [][]byte) RESP {
		return handleExists(store, args)
	})
	d.Register("TYPE", func(args [][]byte) RESP {
		return handleType(store, args)
	})
	d.Register("EXPIRE", func(args [][]byte) RESP {
		return handleExpire(store, args)
	})
	d.Register("TTL", func(args [][]byte) RESP {
		return handleTTL(store, args)
	})
	d.Register("PERSIST", func(args [][]byte) RESP {
		return handlePersist(store, args)
	})

	// List commands
	d.Register("LPUSH", func(args [][]byte) RESP { return handlePush(store, args, true) })
	d.Register("RPUSH", func(args [][]byte) RESP { return handlePush(store, args, false) })
	d.Register("LPOP", func(args [][]byte) RESP { return handlePop(store, args, true) })
	d.Register("RPOP", func(args [][]byte) RESP { return handlePop(store, args, false) })
	d.Register("BLPOP", func(args [][]byte) RESP {
		return handleBLPop(store, args)
	})
	d.Register("LRANGE", func(args [][]byte) RESP { return handleRange(store, args) })
	d.Register("LLEN", func(args [][]byte) RESP { return handleListLen(store, args) })
	d.Register("LINDEX", func(args [][]byte) RESP { return handleIndex(store, args) })

	// Stream commands
	d.Register("XADD", func(args [][]byte) RESP { return handleXADD(store, args) })
	d.Register("XRANGE", func(args [][]byte) RESP { return handleXRange(store, args) })
	d.Register("XREAD", func(args [][]byte) RESP { return handleXRead(store, args) })

	return d
}

func (d *Dispatcher) Register(
	name string,
	handler CommandHandler,
) {
	d.commands[strings.ToUpper(name)] = handler
}

func (d *Dispatcher) Execute(request RESP) RESP {
	if request.Type != Array {
		return ErrorString(
			"ERR Protocol error: expected an array",
		)
	}

	if request.Count < 0 {
		return ErrorString("ERR Protocol error: null array")
	}

	elements, err := request.ArrayElements()
	if err != nil {
		return ErrorString("ERR Protocol error")
	}

	if len(elements) == 0 {
		return ErrorString("ERR empty command")
	}

	args := make([][]byte, len(elements))

	for i, element := range elements {
		if element.Type != Bulk {
			return ErrorString(
				"ERR Protocol error: expected bulk string",
			)
		}

		if element.Count == -1 {
			return ErrorString(
				"ERR Protocol error: null argument",
			)
		}

		args[i] = element.Data
	}

	name := strings.ToUpper(string(args[0]))

	handler, exists := d.commands[name]
	if !exists {
		return ErrorString("ERR unknown command")
	}

	return handler(args)
}

func handlePing(args [][]byte) RESP {
	switch len(args) {
	case 1:
		return SimpleString("PONG")

	case 2:
		return BulkString(args[1])

	default:
		return ErrorString(
			"ERR wrong number of arguments for 'ping' command",
		)
	}
}

func handleEcho(args [][]byte) RESP {
	if len(args) != 2 {
		return ErrorString(
			"ERR wrong number of arguments for 'echo' command",
		)
	}

	return BulkString(args[1])
}

func handleSet(store *Store, args [][]byte) RESP {
	if len(args) < 3 {
		return ErrorString("ERR wrong number of arguments for 'set' command")
	}

	var expiresAt time.Time
	var condition SetCondition = SetAlways
	keepTTL := false
	seenExpiry, seenCondition := false, false

	for i := 3; i < len(args); i++ {
		option := strings.ToUpper(string(args[i]))

		switch option {
		case "EX", "PX":
			if seenExpiry || i+1 >= len(args) {
				return ErrorString("ERR syntax error")
			}

			n, err := strconv.ParseInt(string(args[i+1]), 10, 64)
			if err != nil || n <= 0 {
				return ErrorString("ERR invalid expire time in 'set' command")
			}

			var duration time.Duration
			if option == "EX" {
				if n > int64((time.Duration(1<<63-1))/time.Second) {
					return ErrorString("ERR invalid expire time in 'set' command")
				}
				duration = time.Duration(n) * time.Second
			} else {
				if n > int64((time.Duration(1<<63-1))/time.Millisecond) {
					return ErrorString("ERR invalid expire time in 'set' command")
				}
				duration = time.Duration(n) * time.Millisecond
			}

			expiresAt = time.Now().Add(duration)
			seenExpiry = true
			i++

		case "NX", "XX":
			if seenCondition {
				return ErrorString("ERR syntax error")
			}

			if option == "NX" {
				condition = SetIfNotExists
			} else {
				condition = SetIfExists
			}
			seenCondition = true

		case "KEEPTTL":
			if seenExpiry || keepTTL {
				return ErrorString("ERR syntax error")
			}
			keepTTL = true

		default:
			return ErrorString("ERR syntax error")
		}
	}

	if seenExpiry && keepTTL {
		return ErrorString("ERR syntax error")
	}

	if !store.SetWithOption(
		string(args[1]),
		args[2],
		expiresAt,
		condition,
		keepTTL,
	) {
		return NullBulkString()
	}

	return SimpleString("OK")
}

func handleGet(store *Store, args [][]byte) RESP {
	if len(args) != 2 {
		return ErrorString(
			"ERR wrong number of arguments for 'get' command",
		)
	}

	key := string(args[1])

	value, exists, wrongType := store.GetString(key)
	if wrongType {
		return ErrorString("WRONGTYPE Operation against a key holding the wrong kind of value")
	}
	if !exists {
		return NullBulkString()
	}

	return BulkString(value)

}

func handleDel(store *Store, args [][]byte) RESP {
	if len(args) < 2 {
		return ErrorString(
			"ERR wrong number of arguments for 'del' command",
		)
	}

	keys := make([]string, len(args)-1)

	for i := 1; i < len(args); i++ {
		keys[i-1] = string(args[i])
	}

	deleted := store.Del(keys...)

	return IntegerValue(deleted)
}

func handleExists(store *Store, args [][]byte) RESP {
	if len(args) < 2 {
		return ErrorString(
			"ERR wrong number of arguments for 'exists' command",
		)
	}

	keys := make([]string, len(args)-1)

	for i := 1; i < len(args); i++ {
		keys[i-1] = string(args[i])
	}

	count := store.Exists(keys...)

	return IntegerValue(count)
}

func handleType(store *Store, args [][]byte) RESP {
	if len(args) != 2 {
		return ErrorString(
			"ERR wrong number of arguments for 'type' command",
		)
	}

	key := string(args[1])

	dataType := store.Type(key)

	return SimpleString(dataType)
}

func handleExpire(store *Store, args [][]byte) RESP {
	if len(args) != 3 {
		return ErrorString("ERR wrong number of arguments for 'expire' command")
	}

	seconds, err := strconv.ParseInt(string(args[2]), 10, 64)
	if err != nil {
		return ErrorString("ERR value is not an integer or out of range")
	}

	if seconds > int64((time.Duration(1<<63-1))/time.Second) ||
		seconds < int64((time.Duration(-1<<63))/time.Second) {
		return ErrorString("ERR value is not an integer or out of range")
	}

	if store.Expire(string(args[1]), time.Duration(seconds)*time.Second) {
		return IntegerValue(1)
	}

	return IntegerValue(0)
}

func handleTTL(store *Store, args [][]byte) RESP {
	if len(args) != 2 {
		return ErrorString("ERR wrong number of arguments for 'ttl' command")
	}

	return IntegerValue(store.TTL(string(args[1])))
}

func handlePersist(store *Store, args [][]byte) RESP {
	if len(args) != 2 {
		return ErrorString("ERR wrong number of arguments for 'persist' command")
	}

	if store.Persist(string(args[1])) {
		return IntegerValue(1)
	}

	return IntegerValue(0)
}

func handlePush(store *Store, args [][]byte, left bool) RESP {
	command := "rpush"
	if left {
		command = "lpush"
	}
	if len(args) < 3 {
		return ErrorString("ERR wrong number of arguments for '" + command + "' command")
	}

	values := make([][]byte, len(args)-2)
	for i := 2; i < len(args); i++ {
		values[i-2] = args[i]
	}

	length, wrongType := store.Push(string(args[1]), values, left)
	if wrongType {
		return ErrorString("WRONGTYPE Operation against a key holding the wrong kind of value")
	}
	return IntegerValue(length)
}

func handlePop(store *Store, args [][]byte, left bool) RESP {
	command := "rpop"
	if left {
		command = "lpop"
	}
	if len(args) != 2 && len(args) != 3 {
		return ErrorString("ERR wrong number of arguments for '" + command + "' command")
	}

	count := 1
	withCount := len(args) == 3
	if withCount {
		parsed, err := strconv.ParseInt(string(args[2]), 10, 64)
		if err != nil || parsed < 0 || parsed > int64(int(^uint(0)>>1)) {
			return ErrorString("ERR value is out of range")
		}
		count = int(parsed)
	}

	values, exists, wrongType := store.Pop(string(args[1]), count, left)
	if wrongType {
		return ErrorString("WRONGTYPE Operation against a key holding the wrong kind of value")
	}
	if !withCount {
		if !exists || len(values) == 0 {
			return NullBulkString()
		}
		return BulkString(values[0])
	}
	return bulkArray(values)
}

func handleBLPop(store *Store, args [][]byte) RESP {
	if len(args) < 3 {
		return ErrorString(
			"ERR wrong number of arguments for 'blpop' command",
		)
	}

	// Last argument is timeout in seconds.
	timeoutSeconds, err := strconv.ParseFloat(
		string(args[len(args)-1]),
		64,
	)

	if err != nil || timeoutSeconds < 0 ||
		math.IsNaN(timeoutSeconds) ||
		math.IsInf(timeoutSeconds, 0) {
		return ErrorString(
			"ERR timeout is not a float or out of range",
		)
	}

	if timeoutSeconds > float64(math.MaxInt64)/float64(time.Second) {
		return ErrorString(
			"ERR timeout is not a float or out of range",
		)
	}

	timeout := time.Duration(
		timeoutSeconds * float64(time.Second),
	)

	keys := make([]string, len(args)-2)

	for i := 1; i < len(args)-1; i++ {
		keys[i-1] = string(args[i])
	}

	key, value, found, wrongType := store.BLPop(keys, timeout)

	if wrongType {
		return ErrorString(
			"WRONGTYPE Operation against a key holding the wrong kind of value",
		)
	}

	if !found {
		return RESP{
			Type:  Array,
			Count: -1,
		}
	}

	return bulkArray([][]byte{
		[]byte(key),
		value,
	})
}

func handleRange(store *Store, args [][]byte) RESP {
	if len(args) != 4 {
		return ErrorString("ERR wrong number of arguments for 'lrange' command")
	}
	start, errStart := strconv.ParseInt(string(args[2]), 10, 64)
	stop, errStop := strconv.ParseInt(string(args[3]), 10, 64)
	if errStart != nil || errStop != nil {
		return ErrorString("ERR value is not an integer or out of range")
	}

	values, wrongType := store.Range(string(args[1]), start, stop)
	if wrongType {
		return ErrorString("WRONGTYPE Operation against a key holding the wrong kind of value")
	}
	return bulkArray(values)
}

func handleListLen(store *Store, args [][]byte) RESP {
	if len(args) != 2 {
		return ErrorString("ERR wrong number of arguments for 'llen' command")
	}
	length, wrongType := store.ListLen(string(args[1]))
	if wrongType {
		return ErrorString("WRONGTYPE Operation against a key holding the wrong kind of value")
	}
	return IntegerValue(length)
}

func handleIndex(store *Store, args [][]byte) RESP {
	if len(args) != 3 {
		return ErrorString("ERR wrong number of arguments for 'lindex' command")
	}
	index, err := strconv.ParseInt(string(args[2]), 10, 64)
	if err != nil {
		return ErrorString("ERR value is not an integer or out of range")
	}

	value, exists, wrongType := store.Index(string(args[1]), index)
	if wrongType {
		return ErrorString("WRONGTYPE Operation against a key holding the wrong kind of value")
	}
	if !exists {
		return NullBulkString()
	}
	return BulkString(value)
}

func handleXADD(store *Store, args [][]byte) RESP {
	if len(args) < 4 {
		return ErrorString("ERR wrong number of arguments for 'xadd' command")
	}
	// args[3:] must be an even number of field/value arguments.
	if (len(args)-3)%2 != 0 {
		return ErrorString("ERR syntax error")
	}

	id, err := parseXADDID(string(args[2]))
	if err != nil {
		return ErrorString("ERR Invalid stream ID specified as stream command argument")
	}

	fields := make([][]byte, len(args)-3)
	for i := 3; i < len(args); i++ {
		fields[i-3] = args[i]
	}

	newID, idErr := store.AddStreamEntry(string(args[1]), id, fields)
	switch idErr {
	case StreamIDOK:
		return BulkString([]byte(newID.String()))
	case StreamIDWrongType:
		return ErrorString("WRONGTYPE Operation against a key holding the wrong kind of value")
	case StreamIDZero:
		return ErrorString("ERR The ID specified in XADD must be greater than 0-0")
	case StreamIDTooSmall:
		return ErrorString("ERR The ID specified in XADD is equal or smaller than the target stream top item")
	default:
		return ErrorString("ERR Invalid stream ID specified as stream command argument")
	}
}

func handleXRange(store *Store, args [][]byte) RESP {
	// XRANGE key start end [COUNT count]
	if len(args) != 4 && len(args) != 6 {
		return ErrorString("ERR wrong number of arguments for 'xrange' command")
	}

	start, err := parseStreamRangeID(string(args[2]), true)
	if err != nil {
		return ErrorString("ERR Invalid stream ID specified as stream command argument")
	}
	end, err := parseStreamRangeID(string(args[3]), false)
	if err != nil {
		return ErrorString("ERR Invalid stream ID specified as stream command argument")
	}

	count := int64(-1) // no COUNT given: unlimited
	if len(args) == 6 {
		if !strings.EqualFold(string(args[4]), "COUNT") {
			return ErrorString("ERR syntax error")
		}
		parsed, err := strconv.ParseInt(string(args[5]), 10, 64)
		if err != nil {
			return ErrorString("ERR value is not an integer or out of range")
		}
		if parsed < 0 {
			return ErrorString("ERR COUNT must be greater than 0")
		}
		count = parsed
	}

	entries, wrongType := store.RangeStream(string(args[1]), start, end, count)
	if wrongType {
		return ErrorString("WRONGTYPE Operation against a key holding the wrong kind of value")
	}

	// Nested reply: *N[ *2[$id, *M[$field,$value,...]] ... ]. The encoder's
	// Array branch re-parses Data recursively, so children are pre-encoded
	// bottom-up (same approach as bulkArray). An empty entries slice yields
	// an empty array, Count 0, Data nil -> "*0\r\n".
	if len(entries) == 0 {
		return RESP{Type: Array, Count: 0}
	}
	var data []byte
	for _, entry := range entries {
		fieldsRESP := bulkArray(entry.Fields)
		fieldsEncoded, err := EncodeRESP(fieldsRESP)
		if err != nil {
			return ErrorString("ERR could not encode stream response")
		}
		idEncoded, err := EncodeRESP(BulkString([]byte(entry.ID.String())))
		if err != nil {
			return ErrorString("ERR could not encode stream response")
		}
		innerData := append(append([]byte{}, idEncoded...), fieldsEncoded...)
		inner := RESP{Type: Array, Count: 2, Data: innerData}
		encoded, err := EncodeRESP(inner)
		if err != nil {
			return ErrorString("ERR could not encode stream response")
		}
		data = append(data, encoded...)
	}
	return RESP{Type: Array, Count: len(entries), Data: data}
}

func handleXRead(store *Store, args [][]byte) RESP {
	// XREAD [COUNT count] [BLOCK milliseconds] STREAMS key... id...
	count := int64(-1) // no COUNT given: unlimited
	var timeout *time.Duration
	streamsIdx := -1

	for i := 1; i < len(args); i++ {
		option := strings.ToUpper(string(args[i]))
		switch option {
		case "COUNT", "BLOCK":
			if i+1 >= len(args) {
				return ErrorString("ERR syntax error")
			}
			parsed, err := strconv.ParseInt(string(args[i+1]), 10, 64)
			if err != nil {
				return ErrorString("ERR value is not an integer or out of range")
			}
			if option == "COUNT" {
				if parsed < 0 {
					return ErrorString("ERR COUNT must be greater than 0")
				}
				count = parsed
			} else {
				if parsed < 0 {
					return ErrorString("ERR value is not an integer or out of range")
				}
				// Guard time.Duration overflow for absurd values.
				if parsed > int64((time.Duration(1<<63-1))/time.Millisecond) {
					return ErrorString("ERR value is not an integer or out of range")
				}
				d := time.Duration(parsed) * time.Millisecond
				timeout = &d
			}
			i++
		case "STREAMS":
			streamsIdx = i
		default:
			return ErrorString("ERR syntax error")
		}
		if streamsIdx >= 0 {
			break
		}
	}
	if streamsIdx < 0 {
		return ErrorString("ERR syntax error")
	}

	rest := args[streamsIdx+1:]
	if len(rest) < 2 || len(rest)%2 != 0 {
		return ErrorString("ERR Unbalanced XREAD list of streams: for each stream key an ID must be specified")
	}
	n := len(rest) / 2
	keys := make([]string, n)
	ids := make([]StreamID, n)
	dollar := make([]bool, n)
	for i := 0; i < n; i++ {
		keys[i] = string(rest[i])
		id, isDollar, err := parseStreamXReadID(string(rest[n+i]))
		if err != nil {
			return ErrorString("ERR Invalid stream ID specified as stream command argument")
		}
		ids[i] = id
		dollar[i] = isDollar
	}

	results, wrongType := store.ReadStreams(keys, ids, dollar, count, timeout)
	if wrongType {
		return ErrorString("WRONGTYPE Operation against a key holding the wrong kind of value")
	}
	if len(results) == 0 {
		// Null array: nothing matched (non-blocking, or block timed out).
		return RESP{Type: Array, Count: -1}
	}

	// Nested reply: *N[ *2[$key, *M[ *2[$id, *M[$field,$value,...]] ... ]] ].
	// Children are pre-encoded bottom-up, as in handleXRange.
	var data []byte
	for _, result := range results {
		inner, err := encodeStreamEntriesArray(result.Entries)
		if err != nil {
			return ErrorString("ERR could not encode stream response")
		}
		keyEncoded, err := EncodeRESP(BulkString([]byte(result.Key)))
		if err != nil {
			return ErrorString("ERR could not encode stream response")
		}
		innerData := append(append([]byte{}, keyEncoded...), inner...)
		pair := RESP{Type: Array, Count: 2, Data: innerData}
		encoded, err := EncodeRESP(pair)
		if err != nil {
			return ErrorString("ERR could not encode stream response")
		}
		data = append(data, encoded...)
	}
	return RESP{Type: Array, Count: len(results), Data: data}
}

// encodeStreamEntriesArray encodes a slice of stream entries as a RESP array
// of [id, [field, value, ...]] elements (the entry shape shared by XRANGE
// and XREAD).
func encodeStreamEntriesArray(entries []StreamEntry) ([]byte, error) {
	var data []byte
	for _, entry := range entries {
		fieldsEncoded, err := EncodeRESP(bulkArray(entry.Fields))
		if err != nil {
			return nil, err
		}
		idEncoded, err := EncodeRESP(BulkString([]byte(entry.ID.String())))
		if err != nil {
			return nil, err
		}
		inner := RESP{Type: Array, Count: 2, Data: append(append([]byte{}, idEncoded...), fieldsEncoded...)}
		encoded, err := EncodeRESP(inner)
		if err != nil {
			return nil, err
		}
		data = append(data, encoded...)
	}
	return EncodeRESP(RESP{Type: Array, Count: len(entries), Data: data})
}

func bulkArray(values [][]byte) RESP {
	var data []byte
	for _, value := range values {
		encoded, err := EncodeRESP(BulkString(value))
		if err != nil {
			// BulkString is always encodable; this is a defensive fallback.
			return ErrorString("ERR could not encode list response")
		}
		data = append(data, encoded...)
	}
	return RESP{Type: Array, Count: len(values), Data: data}
}
