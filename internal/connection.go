package internal

import (
	"errors"
	"io"
	"net"
)

func (s *Server) handleConnection(conn net.Conn) {
	defer s.removeConnection(conn)
	defer conn.Close()

	readBufferSize := s.ReadBufferSize
	if readBufferSize <= 0 {
		readBufferSize = 32 * 1024
	}

	maxRequestSize := s.MaxRequestBytes
	if maxRequestSize <= 0 {
		maxRequestSize = 64 * 1024 * 1024
	}

	readBuffer := make([]byte, readBufferSize)
	pending := make([]byte, 0, readBufferSize)

	for {
		n, err := conn.Read(readBuffer)

		if n > 0 {
			pending = append(pending, readBuffer[:n]...)
		}

		// Process all complete requests before handling
		// the next read.
		for len(pending) > 0 {
			consumed, request, parseErr := ParseRESP(pending)

			if errors.Is(parseErr, ErrNeedMore) {
				break
			}

			if parseErr != nil {
				s.writeProtocolError(conn)
				return
			}

			if consumed > maxRequestSize {
				s.writeError(conn, "ERR request too large")
				return
			}

			response := s.Dispatcher.Execute(request)

			encoded, encodeErr := EncodeRESP(response)
			if encodeErr != nil {
				s.Logger.Printf("response encoding error: %v", encodeErr)
				return
			}

			if writeErr := writeAll(conn, encoded); writeErr != nil {
				return
			}

			// Remove only the bytes belonging to this request.
			pending = pending[consumed:]
		}

		if len(pending) > maxRequestSize {
			s.writeError(conn, "ERR request too large")
			return
		}

		if err != nil {
			if !errors.Is(err, io.EOF) {
				s.Logger.Printf("connection read error: %v", err)
			}
			return
		}
	}
}

func (s *Server) writeProtocolError(conn net.Conn) {
	s.writeError(conn, "ERR Protocol error")
}

func (s *Server) writeError(conn net.Conn, message string) {
	response, err := EncodeRESP(ErrorString(message))
	if err != nil {
		return
	}

	_ = writeAll(conn, response)
}

func writeAll(conn net.Conn, data []byte) error {
	for len(data) > 0 {
		n, err := conn.Write(data)
		if err != nil {
			return err
		}

		if n == 0 {
			return io.ErrUnexpectedEOF
		}

		data = data[n:]
	}

	return nil
}
