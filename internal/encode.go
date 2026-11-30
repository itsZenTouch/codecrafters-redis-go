package internal

import (
	"bytes"
	"strconv"
)

func EncodeRESP(resp RESP) []byte {
	var buf bytes.Buffer

	switch resp.Type {
	case String:
		buf.WriteByte('+')
		buf.Write(resp.Data)
		buf.WriteString("\r\n")

	case Error:
		buf.WriteByte('-')
		buf.Write(resp.Data)
		buf.WriteString("\r\n")

	case Integer:
		buf.WriteByte(':')
		buf.Write(resp.Data)
		buf.WriteString("\r\n")

	case Bulk:
		buf.WriteByte('$')
		buf.WriteString(strconv.Itoa(len(resp.Data)))
		buf.WriteString("\r\n")
		buf.Write(resp.Data)
		buf.WriteString("\r\n")

	case Array:
		buf.WriteByte('*')
		buf.WriteString(strconv.Itoa(len(resp.Data)))
		buf.WriteString("\r\n")
		buf.Write(resp.Data)
	}

	return buf.Bytes()
}
