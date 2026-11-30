package internal

import (
	"strings"
)

func HandleCommand(req RESP) RESP {
	if req.Type != Array {
		return RESP{
			Type: Error,
			Data: []byte("ERR invalid request"),
		}
	}

	var args [][]byte

	req.ForEach(func(resp RESP) bool {
		if resp.Type != Bulk {
			return false
		}

		args = append(args, resp.Data)
		return true
	})

	if len(args) == 0 {
		return RESP{
			Type: Error,
			Data: []byte("ERR empty command"),
		}
	}

	switch strings.ToUpper(string(args[0])) {
	case "PING":
		return handlePing(args)

	case "ECHO":
		return handleEcho(args)

	default:
		return RESP{
			Type: Error,
			Data: []byte("ERR unknown command"),
		}
	}
}

func handlePing(args [][]byte) RESP {
	if len(args) > 2 {
		return RESP{
			Type: Error,
			Data: []byte("ERR wrong number of arguments for 'ping' command"),
		}
	}

	if len(args) == 2 {
		return RESP{
			Type: Bulk,
			Data: args[1],
		}
	}

	return RESP{
		Type: String,
		Data: []byte("PONG"),
	}
}

func handleEcho(args [][]byte) RESP {
	if len(args) != 2 {
		return RESP{
			Type: Error,
			Data: []byte("ERR wrong number of arguments for 'echo' command"),
		}
	}

	return RESP{
		Type: Bulk,
		Data: args[1],
	}
}
