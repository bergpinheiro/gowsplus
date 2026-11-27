package gows

import (
	"context"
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
	events   chan interface{}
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
		events:   make(chan interface{}, 8),
	}
	gows := &GoWS{
		Client:  &whatsmeow.Client{Store: &store.Device{}, Log: waLog.Noop},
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
	h.st.handleArchive(&events.Archive{
		JID:       chat,
		Timestamp: at,
		Action: &waSyncAction.ArchiveChatAction{
			Archived:     proto.Bool(true),
			MessageRange: &waSyncAction.SyncActionMessageRange{LastMessageTimestamp: proto.Int64(at.Unix())},
		},
	})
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
		stored, _ := h.archives.GetChatArchive(lid)
		assert.False(t, stored.Archived)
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
