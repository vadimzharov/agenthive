package chatcommand

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"
	"time"

	"github.com/vadimzharov/agenthive/internal/chatchannel/telegram"
	"github.com/vadimzharov/agenthive/internal/chatdispatch"
	"github.com/vadimzharov/agenthive/internal/chatstore"
)

// watchTelegram follows Kubernetes' projected optional Secret file updates.
func watchTelegram(ctx context.Context, tokenFile, base string, store *chatstore.Store, stderr io.Writer) {
	ticker := time.NewTicker(2 * time.Second)
	defer ticker.Stop()
	var current string
	var active *telegram.Channel
	var activeCancel context.CancelFunc
	for {
		select {
		case <-ctx.Done():
			if activeCancel != nil {
				activeCancel()
			}
			if active != nil {
				stopTelegram(active, stderr)
			}
			return
		case <-ticker.C:
		}
		data, err := os.ReadFile(tokenFile)
		if errors.Is(err, os.ErrNotExist) {
			data = nil
		} else if err != nil {
			fmt.Fprintln(stderr, "Telegram token file is unavailable")
			continue
		}
		token := strings.TrimSpace(string(data))
		if token == current {
			continue
		}
		if activeCancel != nil {
			activeCancel()
			activeCancel = nil
		}
		if active != nil {
			stopTelegram(active, stderr)
			active = nil
		}
		current = token
		if token == "" {
			_ = store.SetTelegramStatus(ctx, "off", "", "")
			continue
		}
		_ = store.SetTelegramStatus(ctx, "starting", "", "")
		api, err := telegram.NewAPI(token, base, nil)
		if err != nil {
			fmt.Fprintln(stderr, "could not configure Telegram transport")
			current = ""
			continue
		}
		channel := telegram.NewChannel(api, store)
		dispatch := &chatdispatch.Telegram{Store: store, Channel: channel}
		runCtx, runCancel := context.WithCancel(ctx)
		if err = channel.Start(runCtx, dispatch); err != nil {
			runCancel()
			fmt.Fprintf(stderr, "Telegram connection failed: %v\n", err)
			current = ""
			continue
		}
		active = channel
		activeCancel = runCancel
		go dispatch.RunOutbound(runCtx)
	}
}

func stopTelegram(channel *telegram.Channel, stderr io.Writer) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := channel.Stop(ctx); err != nil {
		fmt.Fprintln(stderr, "Telegram reader did not stop cleanly")
	}
}
