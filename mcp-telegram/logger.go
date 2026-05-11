package main

import (
	"encoding/json"
	"os"
	"sync"
	"time"
)

// LogEntry is written to the JSON log file for every MCP request and response.
type LogEntry struct {
	Time      string `json:"time"`
	Direction string `json:"direction"` // "request" or "response"
	Tool      string `json:"tool,omitempty"`
	Payload   any    `json:"payload"`
}

// JSONLogger writes newline-delimited JSON log entries to a file.
type JSONLogger struct {
	mu  sync.Mutex
	f   *os.File
	enc *json.Encoder
}

func newJSONLogger(path string) (*JSONLogger, error) {
	f, err := os.OpenFile(path, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0644)
	if err != nil {
		return nil, err
	}
	enc := json.NewEncoder(f)
	enc.SetEscapeHTML(false)
	return &JSONLogger{f: f, enc: enc}, nil
}

func (l *JSONLogger) Log(direction, tool string, payload any) {
	entry := LogEntry{
		Time:      time.Now().UTC().Format(time.RFC3339Nano),
		Direction: direction,
		Tool:      tool,
		Payload:   payload,
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	_ = l.enc.Encode(entry)
}

func (l *JSONLogger) Close() error {
	return l.f.Close()
}
