package gows

import (
	"sync"
	"time"

	"go.mau.fi/whatsmeow"
	"go.mau.fi/whatsmeow/appstate"
	"go.mau.fi/whatsmeow/proto/waE2E"
	"go.mau.fi/whatsmeow/types/events"
)

// appStateRecoveryInterval is how long to wait before asking the phone again for the same collection.
const appStateRecoveryInterval = 6 * time.Hour

// appStateCoordinator is what the app state operations of a session share.
type appStateCoordinator struct {
	recoveryMu   sync.Mutex
	recoveryLast map[appstate.WAPatchName]time.Time
	sendMu       sync.Mutex
}

// allowAppStateRecovery reports whether a recovery of the collection may be requested now, and marks it as requested.
func (gows *GoWS) allowAppStateRecovery(name appstate.WAPatchName, now time.Time) bool {
	gows.appState.recoveryMu.Lock()
	defer gows.appState.recoveryMu.Unlock()
	if last, ok := gows.appState.recoveryLast[name]; ok && now.Sub(last) < appStateRecoveryInterval {
		return false
	}
	if gows.appState.recoveryLast == nil {
		gows.appState.recoveryLast = make(map[appstate.WAPatchName]time.Time)
	}
	gows.appState.recoveryLast[name] = now
	return true
}

// forgetAppStateRecovery lets the next failure of the collection ask again, when the request did not go out.
func (gows *GoWS) forgetAppStateRecovery(name appstate.WAPatchName) {
	gows.appState.recoveryMu.Lock()
	defer gows.appState.recoveryMu.Unlock()
	delete(gows.appState.recoveryLast, name)
}

// requestAppStateRecovery asks the phone for a plain copy of a collection whose full sync failed, as WhatsApp Web does.
func (gows *GoWS) requestAppStateRecovery(evt *events.AppStateSyncError) {
	gows.recoverOnSyncError(evt, gows.sendPeerMessage)
}

// RequestAppStateRecovery asks the phone for a collection that never synced, it reports whether the request went out.
func (gows *GoWS) RequestAppStateRecovery(name appstate.WAPatchName) bool {
	sent, err := gows.recoverAppState(name, gows.sendPeerMessage)
	if err != nil {
		gows.Log.Errorf("Failed to request app state %s recovery: %v", name, err)
	}
	return sent
}

func (gows *GoWS) recoverOnSyncError(evt *events.AppStateSyncError, send func(*waE2E.Message) error) {
	if !evt.FullSync {
		return
	}
	sent, err := gows.recoverAppState(evt.Name, send)
	if err != nil {
		gows.Log.Errorf("Failed to request app state %s recovery: %v", evt.Name, err)
	} else if sent {
		gows.Log.Warnf("Full sync of app state %s failed (%v), asked the phone to recover it", evt.Name, evt.Error)
	}
}

func (gows *GoWS) sendPeerMessage(msg *waE2E.Message) error {
	_, err := gows.SendPeerMessage(gows.Context, msg)
	return err
}

// recoverAppState sends the recovery request unless one went out within the interval, a failed one is forgotten.
func (gows *GoWS) recoverAppState(name appstate.WAPatchName, send func(*waE2E.Message) error) (bool, error) {
	if !gows.allowAppStateRecovery(name, time.Now()) {
		return false, nil
	}
	if err := send(whatsmeow.BuildAppStateRecoveryRequest(name)); err != nil {
		gows.forgetAppStateRecovery(name)
		return false, err
	}
	return true, nil
}

// logAppStateRecovered reports a collection the phone sent back after a recovery request.
func (gows *GoWS) logAppStateRecovered(evt *events.AppStateSyncComplete) {
	if evt.Recovery {
		gows.Log.Infof("App state %s recovered from the phone (v%d)", evt.Name, evt.Version)
	}
}
