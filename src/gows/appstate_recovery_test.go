package gows

import (
	"errors"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mau.fi/whatsmeow"
	"go.mau.fi/whatsmeow/appstate"
	"go.mau.fi/whatsmeow/proto/waE2E"
	"go.mau.fi/whatsmeow/types/events"
	waLog "go.mau.fi/whatsmeow/util/log"
)

func newRecoveryGows() *GoWS {
	return &GoWS{Client: &whatsmeow.Client{Log: waLog.Noop}}
}

func TestAllowAppStateRecovery(t *testing.T) {
	gows := &GoWS{}
	now := time.Now()

	assert.True(t, gows.allowAppStateRecovery(appstate.WAPatchRegularLow, now), "first failure asks the phone")
	assert.False(t, gows.allowAppStateRecovery(appstate.WAPatchRegularLow, now.Add(time.Hour)), "within the interval it waits")
	assert.True(t, gows.allowAppStateRecovery(appstate.WAPatchRegular, now.Add(time.Hour)), "each collection has its own interval")
	assert.True(t, gows.allowAppStateRecovery(appstate.WAPatchRegularLow, now.Add(appStateRecoveryInterval)), "after the interval it asks again")
}

func TestAllowAppStateRecoveryAllowsOneOfManyCallers(t *testing.T) {
	gows := &GoWS{}
	now := time.Now()
	var allowed atomic.Int32
	var wg sync.WaitGroup
	for i := 0; i < 50; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if gows.allowAppStateRecovery(appstate.WAPatchRegularLow, now) {
				allowed.Add(1)
			}
		}()
	}
	wg.Wait()

	assert.EqualValues(t, 1, allowed.Load())
}

func TestForgetAppStateRecovery(t *testing.T) {
	gows := &GoWS{}
	now := time.Now()

	assert.True(t, gows.allowAppStateRecovery(appstate.WAPatchRegularLow, now))
	gows.forgetAppStateRecovery(appstate.WAPatchRegularLow)
	assert.True(t, gows.allowAppStateRecovery(appstate.WAPatchRegularLow, now.Add(time.Minute)), "a request that did not go out is retried")
}

func TestRecoverAppState(t *testing.T) {
	t.Run("asks the phone once per interval", func(t *testing.T) {
		gows := &GoWS{}
		var sent []*waE2E.Message
		send := func(msg *waE2E.Message) error {
			sent = append(sent, msg)
			return nil
		}

		ok, err := gows.recoverAppState(appstate.WAPatchRegularLow, send)
		require.NoError(t, err)
		assert.True(t, ok)
		ok, err = gows.recoverAppState(appstate.WAPatchRegularLow, send)
		require.NoError(t, err)
		assert.False(t, ok, "a second ask inside the interval is left alone")
		require.Len(t, sent, 1)
		assert.NotNil(t, sent[0].GetProtocolMessage().GetPeerDataOperationRequestMessage())
	})

	t.Run("a request that did not go out is asked again", func(t *testing.T) {
		gows := &GoWS{}
		boom := errors.New("not connected")

		ok, err := gows.recoverAppState(appstate.WAPatchRegularLow, func(*waE2E.Message) error { return boom })
		assert.ErrorIs(t, err, boom)
		assert.False(t, ok)

		ok, err = gows.recoverAppState(appstate.WAPatchRegularLow, func(*waE2E.Message) error { return nil })
		require.NoError(t, err)
		assert.True(t, ok)
	})
}

func TestRecoverOnSyncError(t *testing.T) {
	countingSend := func(count *int) func(*waE2E.Message) error {
		return func(*waE2E.Message) error {
			*count++
			return nil
		}
	}

	t.Run("a failed full sync asks the phone", func(t *testing.T) {
		gows := newRecoveryGows()
		var count int

		gows.recoverOnSyncError(&events.AppStateSyncError{Name: appstate.WAPatchRegularLow, FullSync: true}, countingSend(&count))

		assert.Equal(t, 1, count)
	})

	t.Run("a failed patch is not a reason to ask", func(t *testing.T) {
		gows := newRecoveryGows()
		var count int

		gows.recoverOnSyncError(&events.AppStateSyncError{Name: appstate.WAPatchRegularLow, FullSync: false}, countingSend(&count))

		assert.Equal(t, 0, count)
	})

	t.Run("the same failure again inside the interval does not ask again", func(t *testing.T) {
		gows := newRecoveryGows()
		var count int
		evt := &events.AppStateSyncError{Name: appstate.WAPatchRegularLow, FullSync: true}

		gows.recoverOnSyncError(evt, countingSend(&count))
		gows.recoverOnSyncError(evt, countingSend(&count))

		assert.Equal(t, 1, count)
	})

	t.Run("a request that did not go out is asked again on the next failure", func(t *testing.T) {
		gows := newRecoveryGows()
		var count int
		evt := &events.AppStateSyncError{Name: appstate.WAPatchRegularLow, FullSync: true}

		gows.recoverOnSyncError(evt, func(*waE2E.Message) error { return errors.New("not connected") })
		gows.recoverOnSyncError(evt, countingSend(&count))

		assert.Equal(t, 1, count)
	})
}
