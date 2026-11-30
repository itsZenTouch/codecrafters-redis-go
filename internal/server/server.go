package server

import (
	"log"
	"net"
	"os"
)

type Server struct {
	addr     string
	listener net.Listener
	logger   *log.Logger
	handlers map[string]CommandHandler
}

type CommandHandler func(args []string) string

func NewServer(addr string) *Server {
	return &Server{
		addr:     addr,
		logger:   log.New(os.Stdout, "[Server] ", log.LstdFlags),
		handlers: make(map[string]CommandHandler),
	}
}
