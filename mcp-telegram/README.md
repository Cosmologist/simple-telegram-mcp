# mcp-telegram

An MCP (Model Context Protocol) server written in Go that exposes a single tool for reading messages from a Telegram channel via MTProto.

## Overview

`mcp-telegram` connects to Telegram using the MTProto protocol (via [gotd/td](https://github.com/gotd/td)) and acts as an MCP server over HTTP/SSE. It exposes one tool — `get_next_message` — that returns the next message in a channel after a given message ID, including text, metadata, and an optional JPEG image.

### Returned message fields

| Field | Description |
|---|---|
| `id` | Message identifier |
| `date` | Publication date (RFC 3339 / UTC) |
| `text` | Text content |
| `reply_to_id` | ID of the message this is a reply to (0 if none) |
| `has_image` | Whether an image is attached in the MCP response |
| *(image content)* | JPEG image: attached photo, first album photo, or video thumbnail |

Images are resized to a maximum of 1024 px on either side and encoded as JPEG at 85 % quality.  
Video thumbnails are extracted with ffmpeg's `thumbnail` filter (picks the most representative frame from the first batch).  
Downloaded media is cached on disk; re-fetching already-cached files is skipped.

---

## Prerequisites

### 1. Telegram API credentials

Register your application at <https://my.telegram.org> to obtain:

- `TELEGRAM_APP_ID` — a numeric application ID
- `TELEGRAM_APP_HASH` — a 32-character hex string

Set them as environment variables before running the server:

```bash
export TELEGRAM_APP_ID=12345678
export TELEGRAM_APP_HASH=0123456789abcdef0123456789abcdef
```

### 2. ffmpeg

`ffmpeg` must be on your `PATH` for video thumbnail extraction.

```bash
# Debian / Ubuntu
sudo apt install ffmpeg

# Arch Linux
sudo pacman -S ffmpeg

# macOS (Homebrew)
brew install ffmpeg
```

### 3. Go 1.22+

Download from <https://go.dev/dl/>.

---

## Building

```bash
git clone https://github.com/your-org/mcp-telegram
cd mcp-telegram

# Download dependencies
go mod tidy

# Compile a statically linked Linux x64 binary
CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -p 1 -ldflags="-s -w" -o mcp-telegram .
```

Or simply use the provided Makefile:

```bash
make build
```

The resulting `mcp-telegram` binary has no external dependencies beyond `ffmpeg`.

---

## Running

```bash
export TELEGRAM_APP_ID=12345678
export TELEGRAM_APP_HASH=0123456789abcdef0123456789abcdef

./mcp-telegram [options]
```

### Command-line options

| Flag | Default | Description |
|---|---|---|
| `-stdio` | `false` | Use stdio transport (Claude Desktop, direct process launch) |
| `-ip` | `127.0.0.1` | IP address to bind the server *(SSE mode only)* |
| `-port` | `64310` | TCP port to bind the server *(SSE mode only)* |
| `-log` | `./mcp.log` | Path to the JSON log file |
| `-cache` | `./cache` | Directory for downloaded media cache |
| `-session` | `./session.json` | Path to the Telegram session file |

### Transports

The server supports two MCP transports selectable at startup:

| Mode | Flag | Use case |
|---|---|---|
| **stdio** | `-stdio` | Claude Desktop, Cursor, any client that spawns the process directly |
| **HTTP/SSE** | *(default)* | Zed, remote/shared deployments, custom clients |

### First run — authentication

On the first run the server performs interactive MTProto authentication via the terminal **before** the MCP transport starts — so interactive login works in both stdio and SSE modes:

1. Enter your phone number (with country code, e.g. `+79001234567`).
2. Enter the confirmation code sent to your Telegram app.
3. If 2FA is enabled, enter your cloud password.

The session is saved to the file specified by `-session`. Subsequent runs reuse the saved session — no re-authentication is required.

> **Tip for stdio mode:** run the binary once manually (without `-stdio`) to complete authentication, then add `-stdio` for your MCP client config. This keeps the auth prompts away from the protocol stream.

---

## MCP tool: `get_next_message`

### Input schema

```json
{
  "channel":    "string  — channel username without @ (e.g. \"durov\")",
  "message_id": "number  — reference message ID; returns the next message after this ID"
}
```

### Output

The tool returns up to two MCP content items:

1. **text** — JSON object:
   ```json
   {
     "id": 42,
     "date": "2024-06-15T09:30:00Z",
     "text": "Message content here",
     "reply_to_id": 40,
     "has_image": true
   }
   ```

2. **image** *(optional)* — Base64-encoded JPEG, `mimeType: "image/jpeg"`

---

## Client configuration examples

### Claude Desktop (stdio)

Add to `~/.config/claude/claude_desktop_config.json` (macOS: `~/Library/Application Support/Claude/claude_desktop_config.json`):

```json
{
  "mcpServers": {
    "telegram": {
      "command": "/path/to/mcp-telegram",
      "args": ["-stdio", "-session", "/path/to/session.json", "-cache", "/path/to/cache"],
      "env": {
        "TELEGRAM_APP_ID": "12345678",
        "TELEGRAM_APP_HASH": "0123456789abcdef0123456789abcdef"
      }
    }
  }
}
```

### Cursor / Zed (stdio)

```json
{
  "mcpServers": {
    "telegram": {
      "command": "/path/to/mcp-telegram",
      "args": ["-stdio"]
    }
  }
}
```

### HTTP/SSE (remote or shared)

Start the server:

```bash
./mcp-telegram -ip 0.0.0.0 -port 64310
```

Point your client at `http://<host>:64310/sse`.

---

## Logging

Every request and response is appended to the log file as a newline-delimited JSON record:

```json
{"time":"2024-06-15T09:30:00.123456789Z","direction":"request","tool":"get_next_message","payload":{"channel":"durov","message_id":41}}
{"time":"2024-06-15T09:30:01.234567890Z","direction":"response","tool":"get_next_message","payload":{"id":42,"date":"2024-06-15T09:30:00Z","text":"Hello","reply_to_id":0,"has_image":false}}
```

---

## Cache layout

```
cache/
├── photo_<id>.jpg          # raw downloaded photo
├── photo_<id>_thumb.jpg    # resized JPEG (served to client)
├── doc_<id>.mp4            # raw downloaded video
└── doc_<id>_thumb.jpg      # video thumbnail JPEG (served to client)
```

---

## License

MIT
