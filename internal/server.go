package internal

import (
	"context"
	"errors"
	"log"
	"net"
	"os"
	"sync"
)

type Server struct {
	Addr   string
	Logger *log.Logger

	Dispatcher *Dispatcher

	MaxRequestBytes int
	ReadBufferSize  int

	mu          sync.Mutex
	connections map[net.Conn]struct{}
}

func NewServer(addr string) *Server {
	return &Server{
		Addr:   addr,
		Logger: log.New(os.Stdout, "[Server] ", log.LstdFlags),

		Dispatcher: NewDispatcher(),

		MaxRequestBytes: 64 * 1024 * 1024,
		ReadBufferSize:  32 * 1024,

		connections: make(map[net.Conn]struct{}),
	}
}

func (s *Server) Serve(ctx context.Context) error {
	listener, err := net.Listen("tcp", s.Addr)
	if err != nil {
		return err
	}
	defer listener.Close()

	s.Logger.Printf("Redis server listening on: %s", s.Addr)

	// Close the listener when the context is canceled.
	go func() {
		<-ctx.Done()
		_ = listener.Close()
	}()

	var wg sync.WaitGroup

	for {
		conn, err := listener.Accept()

		if err != nil {
			if ctx.Err() != nil {
				break
			}

			if errors.Is(err, net.ErrClosed) {
				break
			}

			continue
		}

		s.addConnection(conn)

		s.Logger.Printf("New connection from %s", conn.RemoteAddr())

		wg.Add(1)

		go func() {
			defer wg.Done()
			s.handleConnection(conn)
		}()
	}

	// Close all active connections so their handlers
	// can finish.
	s.closeConnections()

	wg.Wait()

	return nil
}

func (s *Server) addConnection(conn net.Conn) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	if s.connections == nil {
		s.connections = make(map[net.Conn]struct{})
	}

	s.connections[conn] = struct{}{}

	return nil
}

func (s *Server) removeConnection(conn net.Conn) {
	s.mu.Lock()
	defer s.mu.Unlock()

	delete(s.connections, conn)
}

func (s *Server) closeConnections() {
	s.mu.Lock()
	defer s.mu.Unlock()

	for conn := range s.connections {
		_ = conn.Close()
	}
}
