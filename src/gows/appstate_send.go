package gows

import (
	"context"

	"go.mau.fi/whatsmeow/appstate"
)

// SendAppState sends one patch at a time per session, patches sent in parallel on a collection fail with 409.
func (gows *GoWS) SendAppState(ctx context.Context, patch appstate.PatchInfo) error {
	gows.appState.sendMu.Lock()
	defer gows.appState.sendMu.Unlock()
	return gows.Client.SendAppState(ctx, patch)
}
