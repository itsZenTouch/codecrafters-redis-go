package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/signal"
	"syscall"

	"github.com/codecrafters-io/redis-starter-go/internal"
)

func main() {
	// You can use print statements as follows for debugging, they'll be visible when running tests.
	fmt.Println("Logs from your program will appear here!")

	ctx, stop := signal.NotifyContext(
		context.Background(),
		os.Interrupt,
		syscall.SIGTERM,
	)
	defer stop()

	server := internal.NewServer(":6379")

	server.Logger.Printf("Starting Redis-compatible server on: %s", server.Addr)

	if err := server.Serve(ctx); err != nil {
		if !errors.Is(err, context.Canceled) {
			server.Logger.Fatal(err)
		}
	}

	server.Logger.Fatalln("Server stopped")
}
