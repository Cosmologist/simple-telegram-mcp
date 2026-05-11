package main

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"

	"github.com/mark3labs/mcp-go/mcp"
	"github.com/mark3labs/mcp-go/server"
)

// MessageResult is serialised into the MCP text content item.
type MessageResult struct {
	ID        int    `json:"id"`
	Date      string `json:"date"`
	Text      string `json:"text"`
	ReplyToID int    `json:"reply_to_id,omitempty"`
	HasImage  bool   `json:"has_image"`
}

func startMCPServer(
	ctx context.Context,
	addr string,
	tg *TelegramClient,
	opts Options,
	logger *JSONLogger,
) error {
	s := server.NewMCPServer(
		"mcp-telegram",
		"1.0.0",
		server.WithToolCapabilities(false),
	)

	tool := mcp.NewTool(
		"get_next_message",
		mcp.WithDescription(
			"Returns the next message in a Telegram channel chronologically after the given message ID. "+
				"The result contains the message ID, publication date (RFC 3339), text content, "+
				"reply-to message ID (if any), and an optional JPEG image (attached photo, "+
				"first album photo, or video thumbnail).",
		),
		mcp.WithString(
			"channel",
			mcp.Required(),
			mcp.Description("Channel username without the @ prefix (e.g. \"durov\")"),
		),
		mcp.WithNumber(
			"message_id",
			mcp.Required(),
			mcp.Description("ID of the reference message. The tool returns the next message after this ID."),
		),
	)

	s.AddTool(tool, func(ctx context.Context, req mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		channel, err := req.RequireString("channel")
		if err != nil || channel == "" {
			return mcp.NewToolResultError("channel argument is required and must be a non-empty string"), nil
		}
		msgIDFloat, err := req.RequireFloat("message_id")
		if err != nil {
			return mcp.NewToolResultError("message_id argument is required and must be a number"), nil
		}
		msgID := int(msgIDFloat)

		logger.Log("request", "get_next_message", map[string]any{
			"channel":    channel,
			"message_id": msgID,
		})

		msg, err := tg.GetNextMessage(ctx, channel, msgID)
		if err != nil {
			errPayload := map[string]string{"error": err.Error()}
			logger.Log("response", "get_next_message", errPayload)
			return mcp.NewToolResultError(fmt.Sprintf("failed to get next message: %v", err)), nil
		}

		result := MessageResult{
			ID:        msg.ID,
			Date:      msg.Date.Format("2006-01-02T15:04:05Z"),
			Text:      msg.Text,
			ReplyToID: msg.ReplyToID,
			HasImage:  len(msg.ImageData) > 0,
		}

		textJSON, err := json.Marshal(result)
		if err != nil {
			return mcp.NewToolResultError("failed to serialise result"), nil
		}

		logger.Log("response", "get_next_message", result)

		if len(msg.ImageData) > 0 {
			b64 := base64.StdEncoding.EncodeToString(msg.ImageData)
			return &mcp.CallToolResult{
				Content: []mcp.Content{
					mcp.NewTextContent(string(textJSON)),
					mcp.NewImageContent(b64, "image/jpeg"),
				},
			}, nil
		}

		return mcp.NewToolResultText(string(textJSON)), nil
	})

	sse := server.NewSSEServer(s,
		server.WithBaseURL(fmt.Sprintf("http://%s", addr)),
	)

	errCh := make(chan error, 1)
	go func() {
		errCh <- sse.Start(addr)
	}()

	select {
	case err := <-errCh:
		return err
	case <-ctx.Done():
		return nil
	}
}
