package internal

import (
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

	value, exists := store.Get(key)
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
