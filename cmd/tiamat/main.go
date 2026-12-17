package main

import (
	"context"
	"flag"
	"log"
	"os"
	"os/signal"
	"syscall"
	"time"

	"tiamat-harness/internal/app"
)

func main() {
	homeFlag := flag.String("home", "", "Path to Tiamat workspace directory (defaults to ~/.tiamat)")
	hostFlag := flag.String("host", "", "HTTP listen host override")
	portFlag := flag.Int("port", 0, "HTTP listen port override")
	flag.Parse()

	rt, err := app.Start(app.Options{
		HomeDir: *homeFlag,
		Host:    *hostFlag,
		Port:    *portFlag,
	})
	if err != nil {
		log.Fatalf("start tiamat harness: %v", err)
	}

	log.Printf("Tiamat Harness listening on %s (workspace: %s)", rt.URL, rt.Config.HomeDir)

	stop := make(chan os.Signal, 1)
	signal.Notify(stop, os.Interrupt, syscall.SIGTERM)
	<-stop

	log.Println("Shutting down Tiamat Harness...")
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if err := rt.Shutdown(ctx); err != nil {
		log.Printf("graceful shutdown error: %v", err)
	}
}
