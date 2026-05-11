package main

import (
	"context"
	"flag"
	"fmt"
	"log"
	"os"
	"os/signal"
	"syscall"
)

type Options struct {
	BindIP      string
	BindPort    int
	LogFile     string
	CacheDir    string
	SessionFile string
}

func main() {
	var opts Options

	flag.StringVar(&opts.BindIP, "ip", "127.0.0.1", "IP address to bind the MCP server")
	flag.IntVar(&opts.BindPort, "port", 64310, "Port to bind the MCP server")
	flag.StringVar(&opts.LogFile, "log", "./mcp.log", "Path to JSON log file")
	flag.StringVar(&opts.CacheDir, "cache", "./cache", "Path to media cache directory")
	flag.StringVar(&opts.SessionFile, "session", "./session.json", "Path to Telegram session file")
	flag.Parse()

	if err := os.MkdirAll(opts.CacheDir, 0755); err != nil {
		log.Fatalf("Failed to create cache directory %q: %v", opts.CacheDir, err)
	}

	jsonLogger, err := newJSONLogger(opts.LogFile)
	if err != nil {
		log.Fatalf("Failed to open log file: %v", err)
	}
	defer jsonLogger.Close()

	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer cancel()

	log.Println("Initializing Telegram client...")
	tgClient, err := newTelegramClient(ctx, opts)
	if err != nil {
		log.Fatalf("Telegram client error: %v", err)
	}
	log.Println("Telegram client ready.")

	addr := fmt.Sprintf("%s:%d", opts.BindIP, opts.BindPort)
	log.Printf("Starting MCP server on %s", addr)

	if err := startMCPServer(ctx, addr, tgClient, opts, jsonLogger); err != nil {
		log.Fatalf("MCP server error: %v", err)
	}
}
