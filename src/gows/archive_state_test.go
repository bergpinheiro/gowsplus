package gows

import (
	"context"
	"sync"
	"testing"
	"time"

	"github.com/devlikeapro/gows/storage"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mau.fi/whatsmeow"
	"go.mau.fi/whatsmeow/proto/waE2E"
	"go.mau.fi/whatsmeow/proto/waSyncAction"
	"go.mau.fi/whatsmeow/store"
	"go.mau.fi/whatsmeow/types"
	"go.mau.fi/whatsmeow/types/events"
	waLog "go.mau.fi/whatsmeow/util/log"
	"google.golang.org/protobuf/proto"
)

type memoryArchives struct {
	byJID map[string]storage.ChatArchive
}

func (m *memoryArchives) UpsertChatArchive(archive *storage.ChatArchive) error {
	if last, ok := m.byJID[archive.JID.String()]; ok && archive.Timestamp.Before(last.Timestamp) {
		return nil
	}
	m.byJID[archive.JID.String()] = *archive
	return nil
}

func (m *memoryArchives) GetChatArchive(jid types.JID) (*storage.ChatArchive, error) {
	archive, ok := m.byJID[jid.String()]
	if !ok {
		return nil, nil
	}
	return &archive, nil
}

type memorySettings struct {
	byName map[string]storage.Setting
}

func (m *memorySettings) UpsertSetting(setting *storage.Setting) error {
	m.byName[setting.Name] = *setting
	return nil
}

func (m *memorySettings) GetSetting(name string) (*storage.Setting, error) {
	setting, ok := m.byName[name]
	if !ok {
		return nil, nil
	}
	return &setting, nil
}

type lidMap struct {
	pnToLID map[types.JID]types.JID
}

func (f *lidMap) PutManyLIDMappings(context.Context, []store.LIDMapping) error { return nil }
func (f *lidMap) PutLIDMapping(context.Context, types.JID, types.JID) error    { return nil }
func (f *lidMap) GetManyLIDsForPNs(context.Context, []types.JID) (map[types.JID]types.JID, error) {
	return nil, nil
}
func (f *lidMap) GetLIDForPN(_ context.Context, pn types.JID) (types.JID, error) {
	return f.pnToLID[pn], nil
}
func (f *lidMap) GetPNForLID(_ context.Context, lid types.JID) (types.JID, error) {
	for pn, l := range f.pnToLID {
		if l == lid {
			return pn, nil
		}
	}
	return types.EmptyJID, nil
}

func TestShouldUnarchive(t *testing.T) {
	yes, no := true, false
	at := time.Unix(1790000000, 0)
	archived := &storage.ChatArchive{Archived: true, RangeTimestamp: at}

	assert.True(t, ShouldUnarchive(archived, &yes, at.Add(time.Second)), "a newer message takes the chat out")
	assert.False(t, ShouldUnarchive(archived, &yes, at), "a message the archive already covers does not")
	assert.False(t, ShouldUnarchive(archived, &yes, at.Add(-time.Hour)), "an older message does not")
	assert.False(t, ShouldUnarchive(archived, &no, at.Add(time.Second)), "the app keeps the chat archived when it is set to")
	assert.False(t, ShouldUnarchive(archived, nil, at.Add(time.Second)), "an unknown setting is not guessed")
	assert.False(t, ShouldUnarchive(nil, &yes, at.Add(time.Second)), "an unknown chat is not guessed")
	assert.False(t, ShouldUnarchive(&storage.ChatArchive{Archived: false, RangeTimestamp: at}, &yes, at.Add(time.Second)), "a chat that is not archived stays so")
	assert.False(t, ShouldUnarchive(&storage.ChatArchive{Archived: true}, &yes, at.Add(time.Second)), "an archive without a range is not guessed")
}

type archiveStateHarness struct {
	st       *StorageEventHandler
	archives *memoryArchives
	settings *memorySettings
	lids     *lidMap
	events   chan interface{}
	cancel   context.CancelFunc
}

func newArchiveStateHarness(t *testing.T) *archiveStateHarness {
	t.Helper()
	previous := UnarchiveOnMessage
	UnarchiveOnMessage = true
	t.Cleanup(func() { UnarchiveOnMessage = previous })

	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	h := &archiveStateHarness{
		archives: &memoryArchives{byJID: map[string]storage.ChatArchive{}},
		settings: &memorySettings{byName: map[string]storage.Setting{}},
		lids:     &lidMap{pnToLID: map[types.JID]types.JID{}},
		events:   make(chan interface{}, 64),
		cancel:   cancel,
	}
	gows := &GoWS{
		Client:  &whatsmeow.Client{Store: &store.Device{LIDs: h.lids}, Log: waLog.Noop},
		Context: ctx,
		events:  h.events,
	}
	h.st = &StorageEventHandler{
		gows:    gows,
		log:     waLog.Noop,
		storage: &storage.Storage{ChatArchive: h.archives, Settings: h.settings},
	}
	return h
}

func (h *archiveStateHarness) archive(chat types.JID, at time.Time) {
	h.archiveAt(chat, at, at)
}

// archiveAt is an archive of the messages up to rangeAt, changed on the phone at changedAt
func (h *archiveStateHarness) archiveAt(chat types.JID, rangeAt time.Time, changedAt time.Time) {
	h.st.handleArchive(&events.Archive{
		JID:       chat,
		Timestamp: changedAt,
		Action: &waSyncAction.ArchiveChatAction{
			Archived:     proto.Bool(true),
			MessageRange: &waSyncAction.SyncActionMessageRange{LastMessageTimestamp: proto.Int64(rangeAt.Unix())},
		},
	})
}

func (h *archiveStateHarness) stored(chat types.JID) *storage.ChatArchive {
	h.st.archive.chatMu.Lock()
	defer h.st.archive.chatMu.Unlock()
	archive, _ := h.archives.GetChatArchive(chat)
	return archive
}

func (h *archiveStateHarness) setUnarchiveChats(value bool) {
	h.st.handleUnarchiveChatsSetting(&events.UnarchiveChatsSetting{
		Timestamp: time.Now(),
		Action:    &waSyncAction.UnarchiveChatsSetting{UnarchiveChats: proto.Bool(value)},
	})
}

func (h *archiveStateHarness) emitted() []*events.Archive {
	var out []*events.Archive
	for {
		select {
		case evt := <-h.events:
			out = append(out, evt.(*events.Archive))
		default:
			return out
		}
	}
}

func textMessage(chat types.JID, at time.Time, fromMe bool) *events.Message {
	return &events.Message{
		Info: types.MessageInfo{
			MessageSource: types.MessageSource{Chat: chat, IsFromMe: fromMe},
			ID:            "ABC",
			Timestamp:     at,
		},
		Message: &waE2E.Message{Conversation: proto.String("hi")},
	}
}

func TestUnarchiveOnMessage(t *testing.T) {
	lid := types.NewJID("123456789", types.HiddenUserServer)
	archivedAt := time.Unix(1790000000, 0)
	after := archivedAt.Add(time.Minute)

	t.Run("a new message takes the chat out and says so once", func(t *testing.T) {
		h := newArchiveStateHarness(t)
		h.setUnarchiveChats(true)
		h.archive(lid, archivedAt)

		h.st.unarchiveOnMessage(textMessage(lid, after, false))
		h.st.unarchiveOnMessage(textMessage(lid, after.Add(time.Second), false))

		out := h.emitted()
		require.Len(t, out, 1)
		assert.Equal(t, lid, out[0].JID)
		assert.False(t, out[0].Action.GetArchived())
		assert.False(t, out[0].FromFullSync)
		assert.Equal(t, after, out[0].Timestamp)
		assert.False(t, h.stored(lid).Archived)
	})

	t.Run("a message sent by this account counts too", func(t *testing.T) {
		h := newArchiveStateHarness(t)
		h.setUnarchiveChats(true)
		h.archive(lid, archivedAt)

		h.st.unarchiveOnMessage(textMessage(lid, after, true))

		assert.Len(t, h.emitted(), 1)
	})

	t.Run("it archives again after the phone archives the chat again", func(t *testing.T) {
		h := newArchiveStateHarness(t)
		h.setUnarchiveChats(true)
		h.archive(lid, archivedAt)
		h.st.unarchiveOnMessage(textMessage(lid, after, false))
		h.archive(lid, after.Add(time.Hour))

		h.st.unarchiveOnMessage(textMessage(lid, after.Add(2*time.Hour), false))

		assert.Len(t, h.emitted(), 2)
	})

	t.Run("nothing is said when something is not known or the message does not count", func(t *testing.T) {
		reaction := textMessage(lid, after, false)
		reaction.Message = &waE2E.Message{ReactionMessage: &waE2E.ReactionMessage{Text: proto.String("x")}}
		cases := map[string]func(h *archiveStateHarness) *events.Message{
			"the setting is not known": func(h *archiveStateHarness) *events.Message {
				h.archive(lid, archivedAt)
				return textMessage(lid, after, false)
			},
			"the app keeps chats archived": func(h *archiveStateHarness) *events.Message {
				h.setUnarchiveChats(false)
				h.archive(lid, archivedAt)
				return textMessage(lid, after, false)
			},
			"the chat is not known": func(h *archiveStateHarness) *events.Message {
				h.setUnarchiveChats(true)
				return textMessage(lid, after, false)
			},
			"the message is older than the archive": func(h *archiveStateHarness) *events.Message {
				h.setUnarchiveChats(true)
				h.archive(lid, archivedAt)
				return textMessage(lid, archivedAt.Add(-time.Minute), false)
			},
			"a reaction does not count": func(h *archiveStateHarness) *events.Message {
				h.setUnarchiveChats(true)
				h.archive(lid, archivedAt)
				return reaction
			},
			"the message is in the same second the archive covers": func(h *archiveStateHarness) *events.Message {
				h.setUnarchiveChats(true)
				h.archive(lid, archivedAt)
				return textMessage(lid, archivedAt, false)
			},
			"the message could not be read": func(h *archiveStateHarness) *events.Message {
				h.setUnarchiveChats(true)
				h.archive(lid, archivedAt)
				unread := textMessage(lid, after, false)
				unread.Message = nil
				return unread
			},
			"the chat is the status broadcast": func(h *archiveStateHarness) *events.Message {
				h.setUnarchiveChats(true)
				h.archive(types.StatusBroadcastJID, archivedAt)
				return textMessage(types.StatusBroadcastJID, after, false)
			},
			"the feature is off": func(h *archiveStateHarness) *events.Message {
				UnarchiveOnMessage = false
				h.setUnarchiveChats(true)
				h.archive(lid, archivedAt)
				return textMessage(lid, after, false)
			},
		}
		for name, prepare := range cases {
			t.Run(name, func(t *testing.T) {
				h := newArchiveStateHarness(t)
				msg := prepare(h)

				h.st.unarchiveOnMessage(msg)

				assert.Empty(t, h.emitted())
			})
		}
	})
}

func TestHandleArchiveIgnoresAnEntryWithoutAChat(t *testing.T) {
	h := newArchiveStateHarness(t)

	h.archive(types.NewJID("0", types.DefaultUserServer), time.Unix(1790000000, 0))

	assert.Empty(t, h.archives.byJID)
}

func TestUnarchiveOnMessageOfAGroup(t *testing.T) {
	group := types.NewJID("120363000000000000", types.GroupServer)
	archivedAt := time.Unix(1790000000, 0)
	h := newArchiveStateHarness(t)
	h.setUnarchiveChats(true)
	h.archive(group, archivedAt)

	h.st.unarchiveOnMessage(textMessage(group, archivedAt.Add(time.Minute), false))

	out := h.emitted()
	require.Len(t, out, 1)
	assert.Equal(t, group, out[0].JID)
}

func TestUnarchiveOnMessageSaysOnceWhenTheStoredChangeIsNewer(t *testing.T) {
	lid := types.NewJID("123456789", types.HiddenUserServer)
	archivedAt := time.Unix(1790000000, 0)
	h := newArchiveStateHarness(t)
	h.setUnarchiveChats(true)
	// the archive was stored with a time after the message, a clock that is ahead
	h.archiveAt(lid, archivedAt, archivedAt.Add(time.Hour))

	h.st.unarchiveOnMessage(textMessage(lid, archivedAt.Add(time.Minute), false))
	h.st.unarchiveOnMessage(textMessage(lid, archivedAt.Add(2*time.Minute), false))

	assert.Len(t, h.emitted(), 1)
	assert.False(t, h.stored(lid).Archived)
}

func TestUnarchiveOnMessageWithAPhoneNumberAndALID(t *testing.T) {
	pn := types.NewJID("5511999990000", types.DefaultUserServer)
	lid := types.NewJID("123456789", types.HiddenUserServer)
	archivedAt := time.Unix(1790000000, 0)
	after := archivedAt.Add(time.Minute)

	t.Run("the newest row decides, an old row of the other JID does not", func(t *testing.T) {
		h := newArchiveStateHarness(t)
		h.lids.pnToLID[pn] = lid
		h.setUnarchiveChats(true)
		h.archiveAt(pn, archivedAt, archivedAt)
		require.NoError(t, h.archives.UpsertChatArchive(&storage.ChatArchive{
			JID: lid, Archived: false, RangeTimestamp: archivedAt, Timestamp: archivedAt.Add(time.Hour),
		}))

		h.st.unarchiveOnMessage(textMessage(pn, after, false))
		h.st.unarchiveOnMessage(textMessage(lid, after, false))

		assert.Empty(t, h.emitted())
	})

	t.Run("a chat archived under the phone number is found by its LID", func(t *testing.T) {
		h := newArchiveStateHarness(t)
		h.lids.pnToLID[pn] = lid
		h.setUnarchiveChats(true)
		h.archive(pn, archivedAt)

		h.st.unarchiveOnMessage(textMessage(lid, after, false))

		out := h.emitted()
		require.Len(t, out, 1)
		assert.Equal(t, pn, out[0].JID)
	})

	t.Run("a chat archived under the LID is found by its phone number", func(t *testing.T) {
		h := newArchiveStateHarness(t)
		h.lids.pnToLID[pn] = lid
		h.setUnarchiveChats(true)
		h.archive(lid, archivedAt)

		h.st.unarchiveOnMessage(textMessage(pn, after, false))

		out := h.emitted()
		require.Len(t, out, 1)
		assert.Equal(t, lid, out[0].JID)
	})
}

func TestUnarchiveChatsSetting(t *testing.T) {
	lid := types.NewJID("123456789", types.HiddenUserServer)
	archivedAt := time.Unix(1790000000, 0)

	t.Run("a change of the setting is picked up", func(t *testing.T) {
		h := newArchiveStateHarness(t)
		h.setUnarchiveChats(true)
		h.archive(lid, archivedAt)
		h.setUnarchiveChats(false)

		h.st.unarchiveOnMessage(textMessage(lid, archivedAt.Add(time.Minute), false))

		assert.Empty(t, h.emitted())
	})

	t.Run("a change without an action is ignored", func(t *testing.T) {
		h := newArchiveStateHarness(t)
		h.st.handleUnarchiveChatsSetting(&events.UnarchiveChatsSetting{Timestamp: time.Now()})
		h.archive(lid, archivedAt)

		h.st.unarchiveOnMessage(textMessage(lid, archivedAt.Add(time.Minute), false))

		assert.Empty(t, h.settings.byName)
		assert.Empty(t, h.emitted())
	})
}

func TestUnarchiveOnMessageDoesNotHoldTheChatStateWhileEmitting(t *testing.T) {
	lid := types.NewJID("123456789", types.HiddenUserServer)
	other := types.NewJID("987654321", types.HiddenUserServer)
	archivedAt := time.Unix(1790000000, 0)
	h := newArchiveStateHarness(t)
	h.st.gows.events = make(chan interface{}) // nobody reads, the emit blocks
	h.setUnarchiveChats(true)
	h.archive(lid, archivedAt)

	emitted := make(chan struct{})
	go func() {
		h.st.unarchiveOnMessage(textMessage(lid, archivedAt.Add(time.Minute), false))
		close(emitted)
	}()
	require.Eventually(t, func() bool { return !h.stored(lid).Archived }, 2*time.Second, time.Millisecond)

	stored := make(chan struct{})
	go func() {
		h.archive(other, archivedAt)
		close(stored)
	}()
	select {
	case <-stored:
	case <-time.After(2 * time.Second):
		t.Fatal("the archive state of another chat waited for the blocked emit")
	}

	h.cancel()
	select {
	case <-emitted:
	case <-time.After(2 * time.Second):
		t.Fatal("the emit did not stop with the session")
	}
}

func TestArchiveStateIsSafeWithConcurrentEvents(t *testing.T) {
	lid := types.NewJID("123456789", types.HiddenUserServer)
	archivedAt := time.Unix(1790000000, 0)
	h := newArchiveStateHarness(t)
	h.setUnarchiveChats(true)

	var wg sync.WaitGroup
	for i := 0; i < 20; i++ {
		wg.Add(2)
		go func(i int) {
			defer wg.Done()
			h.archive(lid, archivedAt.Add(time.Duration(i)*time.Hour))
		}(i)
		go func(i int) {
			defer wg.Done()
			h.st.unarchiveOnMessage(textMessage(lid, archivedAt.Add(time.Duration(i)*time.Hour+time.Minute), false))
		}(i)
	}
	wg.Wait()

	assert.LessOrEqual(t, len(h.emitted()), 20)
}
