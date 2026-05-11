package main

import (
	"context"
	"fmt"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/gotd/td/session"
	"github.com/gotd/td/telegram"
	"github.com/gotd/td/telegram/auth"
	"github.com/gotd/td/tg"
	"go.uber.org/zap"
)

// TelegramClient wraps the gotd/td client and exposes high-level helpers.
type TelegramClient struct {
	api      *tg.Client
	cacheDir string
	media    *MediaProcessor
}

// ChannelMessage is the result returned by GetNextMessage.
type ChannelMessage struct {
	ID        int
	Date      time.Time
	Text      string
	ReplyToID int    // 0 if not a reply
	ImageData []byte // JPEG, nil if no image
}

// terminalAuth implements auth.UserAuthenticator for interactive console login.
type terminalAuth struct{}

func (terminalAuth) Phone(_ context.Context) (string, error) {
	fmt.Print("Enter your phone number (with country code, e.g. +79001234567): ")
	var phone string
	if _, err := fmt.Scan(&phone); err != nil {
		return "", err
	}
	return strings.TrimSpace(phone), nil
}

func (terminalAuth) Password(_ context.Context) (string, error) {
	fmt.Print("Enter your 2FA password (leave empty and press Enter if none): ")
	var pass string
	fmt.Scan(&pass)
	return strings.TrimSpace(pass), nil
}

func (terminalAuth) Code(_ context.Context, _ *tg.AuthSentCode) (string, error) {
	fmt.Print("Enter the code sent to your Telegram: ")
	var code string
	if _, err := fmt.Scan(&code); err != nil {
		return "", err
	}
	return strings.TrimSpace(code), nil
}

func (terminalAuth) AcceptTermsOfService(_ context.Context, tos tg.HelpTermsOfService) error {
	fmt.Printf("Telegram Terms of Service:\n%s\n\nDo you accept? (y/n): ", tos.Text)
	var answer string
	fmt.Scan(&answer)
	if strings.ToLower(strings.TrimSpace(answer)) != "y" {
		return fmt.Errorf("terms of service not accepted")
	}
	return nil
}

func (terminalAuth) SignUp(_ context.Context) (auth.UserInfo, error) {
	fmt.Print("First name: ")
	var firstName string
	fmt.Scan(&firstName)
	fmt.Print("Last name: ")
	var lastName string
	fmt.Scan(&lastName)
	return auth.UserInfo{
		FirstName: strings.TrimSpace(firstName),
		LastName:  strings.TrimSpace(lastName),
	}, nil
}

// newTelegramClient creates and authenticates the Telegram MTProto client.
// On first run it prompts the user in the terminal; subsequent runs reuse the session file.
func newTelegramClient(ctx context.Context, opts Options) (*TelegramClient, error) {
	appIDStr := os.Getenv("TELEGRAM_APP_ID")
	appHash := os.Getenv("TELEGRAM_APP_HASH")
	if appIDStr == "" || appHash == "" {
		return nil, fmt.Errorf(
			"TELEGRAM_APP_ID and TELEGRAM_APP_HASH environment variables must be set.\n" +
				"Obtain them at https://my.telegram.org")
	}
	appID, err := strconv.Atoi(appIDStr)
	if err != nil {
		return nil, fmt.Errorf("invalid TELEGRAM_APP_ID: %w", err)
	}

	logger, _ := zap.NewProduction()
	defer logger.Sync() //nolint:errcheck

	client := telegram.NewClient(appID, appHash, telegram.Options{
		SessionStorage: &session.FileStorage{Path: opts.SessionFile},
		Logger:         logger.Named("td"),
	})

	ready := make(chan *tg.Client, 1)
	clientErr := make(chan error, 1)

	go func() {
		err := client.Run(ctx, func(ctx context.Context) error {
			flow := auth.NewFlow(terminalAuth{}, auth.SendCodeOptions{})
			if err := client.Auth().IfNecessary(ctx, flow); err != nil {
				return fmt.Errorf("auth: %w", err)
			}
			ready <- client.API()
			<-ctx.Done()
			return nil
		})
		if err != nil && ctx.Err() == nil {
			clientErr <- err
		}
	}()

	select {
	case api := <-ready:
		mp := newMediaProcessor(api, opts.CacheDir)
		return &TelegramClient{api: api, cacheDir: opts.CacheDir, media: mp}, nil
	case err := <-clientErr:
		return nil, err
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

// GetNextMessage returns the message in channelUsername that follows afterID chronologically
// (i.e. the message with the smallest ID strictly greater than afterID).
func (c *TelegramClient) GetNextMessage(ctx context.Context, channelUsername string, afterID int) (*ChannelMessage, error) {
	username := strings.TrimPrefix(channelUsername, "@")

	resolved, err := c.api.ContactsResolveUsername(ctx, &tg.ContactsResolveUsernameRequest{Username: username})
	if err != nil {
		return nil, fmt.Errorf("resolve username %q: %w", username, err)
	}

	inputPeer, err := resolveChannelPeer(resolved)
	if err != nil {
		return nil, err
	}

	// Messages are returned newest-first.  We page through all messages with
	// ID > afterID until we exhaust the window, then take the oldest one.
	var candidates []*tg.Message
	offsetID := 0

	for {
		result, err := c.api.MessagesGetHistory(ctx, &tg.MessagesGetHistoryRequest{
			Peer:     inputPeer,
			OffsetID: offsetID,
			MinID:    afterID,
			Limit:    100,
		})
		if err != nil {
			return nil, fmt.Errorf("get history: %w", err)
		}

		msgs := extractMessages(result)
		if len(msgs) == 0 {
			break
		}
		candidates = append(candidates, msgs...)
		if len(msgs) < 100 {
			break // received the last (oldest) batch
		}
		// There are more old messages — paginate backward.
		offsetID = msgs[len(msgs)-1].ID
	}

	if len(candidates) == 0 {
		return nil, fmt.Errorf("no messages after ID %d in channel %q", afterID, channelUsername)
	}

	// The last element has the smallest ID → chronologically next after afterID.
	raw := candidates[len(candidates)-1]
	return c.buildMessage(ctx, raw)
}

// buildMessage converts a raw tg.Message into our ChannelMessage.
func (c *TelegramClient) buildMessage(ctx context.Context, msg *tg.Message) (*ChannelMessage, error) {
	out := &ChannelMessage{
		ID:   msg.ID,
		Date: time.Unix(int64(msg.Date), 0).UTC(),
		Text: msg.Message,
	}

	if msg.ReplyTo != nil {
		if rh, ok := msg.ReplyTo.(*tg.MessageReplyHeader); ok {
			out.ReplyToID = rh.ReplyToMsgID
		}
	}

	imgData, err := c.media.ExtractImage(ctx, msg)
	if err != nil {
		// Non-fatal: log but continue without image.
		fmt.Fprintf(os.Stderr, "warning: extracting image for msg %d: %v\n", msg.ID, err)
	} else {
		out.ImageData = imgData
	}

	return out, nil
}

// resolveChannelPeer extracts a channel InputPeer from the ContactsResolvedPeer response.
func resolveChannelPeer(resolved *tg.ContactsResolvedPeer) (tg.InputPeerClass, error) {
	peerChan, ok := resolved.Peer.(*tg.PeerChannel)
	if !ok {
		return nil, fmt.Errorf("target is not a channel (peer type %T)", resolved.Peer)
	}
	for _, chat := range resolved.Chats {
		if ch, ok := chat.(*tg.Channel); ok && ch.ID == peerChan.ChannelID {
			return ch.AsInputPeer(), nil
		}
	}
	return nil, fmt.Errorf("channel %d not found in resolved chats", peerChan.ChannelID)
}

// extractMessages normalises the polymorphic MessagesGetHistory response.
func extractMessages(result tg.MessagesMessagesClass) []*tg.Message {
	var raw []tg.MessageClass
	switch r := result.(type) {
	case *tg.MessagesMessages:
		raw = r.Messages
	case *tg.MessagesMessagesSlice:
		raw = r.Messages
	case *tg.MessagesChannelMessages:
		raw = r.Messages
	}
	var out []*tg.Message
	for _, m := range raw {
		if msg, ok := m.(*tg.Message); ok {
			out = append(out, msg)
		}
	}
	return out
}
