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
	Stdio       bool // when true, use stdio transport instead of HTTP/SSE
}

func main() {
	var opts Options

	flag.BoolVar(&opts.Stdio, "stdio", false, "Use stdio transport (for Claude Desktop / direct process launch)")
	flag.StringVar(&opts.BindIP, "ip", "127.0.0.1", "IP address to bind the MCP server (HTTP/SSE mode only)")
	flag.IntVar(&opts.BindPort, "port", 64310, "Port to bind the MCP server (HTTP/SSE mode only)")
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

	// In stdio mode stdin is reserved for the MCP protocol after auth.
	// Telegram auth (phone/code prompts) happens here — before the transport starts —
	// so interactive login still works on first run.
	log.Println("Initializing Telegram client...")
	tgClient, err := newTelegramClient(ctx, opts)
	if err != nil {
		log.Fatalf("Telegram client error: %v", err)
	}
	log.Println("Telegram client ready.")

	if opts.Stdio {
		log.Println("Starting MCP server (stdio transport)")
		if err := startMCPServerStdio(ctx, tgClient, jsonLogger); err != nil {
			log.Fatalf("MCP stdio server error: %v", err)
		}
		return
	}

	addr := fmt.Sprintf("%s:%d", opts.BindIP, opts.BindPort)
	log.Printf("Starting MCP server (SSE transport) on http://%s", addr)
	if err := startMCPServerSSE(ctx, addr, tgClient, jsonLogger); err != nil {
		log.Fatalf("MCP SSE server error: %v", err)
	}
}
