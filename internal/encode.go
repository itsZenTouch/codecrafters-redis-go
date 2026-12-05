package internal

import (
	"strconv"
)

func AppendRESP(dst []byte, resp RESP) ([]byte, error) {
	switch resp.Type {
	case String:
		dst = append(dst, '+')
		dst = append(dst, resp.Data...)
		dst = append(dst, '\r', '\n')

	case Error:
		dst = append(dst, '-')
		dst = append(dst, resp.Data...)
		dst = append(dst, '\r', '\n')

	case Integer:
		if !validInteger(resp.Data) {
			return nil, ErrProtocol
		}

		dst = append(dst, ':')
		dst = append(dst, resp.Data...)
		dst = append(dst, '\r', '\n')

	case Bulk:
		if resp.Count == -1 {
			return append(dst, '$', '-', '1', '\r', '\n'), nil
		}

		dst = append(dst, '$')
		dst = strconv.AppendInt(dst, int64(len(resp.Data)), 10)
		dst = append(dst, '\r', '\n')
		dst = append(dst, resp.Data...)
		dst = append(dst, '\r', '\n')

	case Array:
		if resp.Count == -1 {
			return append(dst, '*', '-', '1', '\r', '\n'), nil
		}

		elements, err := resp.ArrayElements()
		if err != nil {
			return nil, err
		}

		dst = append(dst, '*')
		dst = strconv.AppendInt(dst, int64(len(elements)), 10)
		dst = append(dst, '\r', '\n')

		for _, element := range elements {
			dst, err = AppendRESP(dst, element)
			if err != nil {
				return nil, err
			}
		}

	default:
		return nil, ErrProtocol
	}
	return dst, nil
}

func EncodeRESP(resp RESP) ([]byte, error) {
	return AppendRESP(nil, resp)
}

func SimpleString(value string) RESP {
	return RESP{
		Type: String,
		Data: []byte(value),
	}
}

func BulkString(value []byte) RESP {
	return RESP{
		Type: Bulk,
		Data: value,
	}
}

func ErrorString(value string) RESP {
	return RESP{
		Type: Error,
		Data: []byte(value),
	}
}

func IntegerValue(value int64) RESP {
	return RESP{
		Type: Integer,
		Data: strconv.AppendInt(nil, value, 10),
	}
}

func NullBulkString() RESP {
	return RESP{
		Type:  Bulk,
		Count: -1,
	}
}
