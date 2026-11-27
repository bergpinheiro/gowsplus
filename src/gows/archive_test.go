package gows

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/devlikeapro/gows/storage"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mau.fi/whatsmeow/appstate"
	"go.mau.fi/whatsmeow/types"
	"go.mau.fi/whatsmeow/types/events"
)

type fakeLIDs struct {
	lids map[string]types.JID
	err  error
}

func (f fakeLIDs) GetLIDForPN(ctx context.Context, pn types.JID) (types.JID, error) {
	return f.lids[pn.String()], f.err
}

func TestChatIndexJID(t *testing.T) {
	pn := types.NewJID("5511999990000", types.DefaultUserServer)
	lid := types.NewJID("123456789", types.HiddenUserServer)
	group := types.NewJID("120363000000000000", types.GroupServer)
	lids := fakeLIDs{lids: map[string]types.JID{pn.String(): lid}}

	t.Run("phone number becomes its LID", func(t *testing.T) {
		got, err := ChatIndexJID(context.Background(), lids, pn)
		require.NoError(t, err)
		assert.Equal(t, lid, got)
	})
	t.Run("a device of the phone number is dropped first", func(t *testing.T) {
		got, err := ChatIndexJID(context.Background(), lids, types.NewADJID("5511999990000", 0, 12))
		require.NoError(t, err)
		assert.Equal(t, lid, got)
		assert.Zero(t, got.Device)
	})
	t.Run("phone number without a LID stays", func(t *testing.T) {
		got, err := ChatIndexJID(context.Background(), fakeLIDs{}, pn)
		require.NoError(t, err)
		assert.Equal(t, pn, got)
	})
	t.Run("no LID store keeps the phone number", func(t *testing.T) {
		got, err := ChatIndexJID(context.Background(), nil, pn)
		require.NoError(t, err)
		assert.Equal(t, pn, got)
	})
	t.Run("LID and group stay", func(t *testing.T) {
		got, err := ChatIndexJID(context.Background(), lids, lid)
		require.NoError(t, err)
		assert.Equal(t, lid, got)
		got, err = ChatIndexJID(context.Background(), lids, group)
		require.NoError(t, err)
		assert.Equal(t, group, got)
	})
	t.Run("a failed lookup is not swallowed", func(t *testing.T) {
		boom := errors.New("boom")
		_, err := ChatIndexJID(context.Background(), fakeLIDs{err: boom}, pn)
		assert.ErrorIs(t, err, boom)
	})
	t.Run("what is not a contact or a group is refused", func(t *testing.T) {
		for _, jid := range []types.JID{
			types.StatusBroadcastJID,
			types.NewJID("120363000000000000", types.NewsletterServer),
			types.NewJID("1700000000", types.BroadcastServer),
			types.NewJID("123456789", types.HostedLIDServer),
			types.NewJID("5511999990000", types.BotServer),
		} {
			_, err := ChatIndexJID(context.Background(), lids, jid)
			assert.ErrorIs(t, err, ErrChatNotArchivable, jid.String())
		}
	})
}

func storedMessage(chat types.JID, id string, fromMe bool, isGroup bool, sender types.JID, at time.Time) *storage.StoredMessage {
	return &storage.StoredMessage{Message: &events.Message{Info: types.MessageInfo{
		MessageSource: types.MessageSource{Chat: chat, Sender: sender, IsFromMe: fromMe, IsGroup: isGroup},
		ID:            id,
		Timestamp:     at,
	}}}
}

func TestBuildArchiveChat(t *testing.T) {
	lid := types.NewJID("123456789", types.HiddenUserServer)
	at := time.Unix(1790000000, 0)
	last := storedMessage(lid, "ABC", false, false, lid, at)

	t.Run("archive writes the LID index, the last message and unpins", func(t *testing.T) {
		patch := BuildArchiveChat(lid, true, last)

		assert.Equal(t, appstate.WAPatchRegularLow, patch.Type)
		require.Len(t, patch.Mutations, 2)
		archive := patch.Mutations[0]
		assert.Equal(t, []string{appstate.IndexArchive, lid.String()}, archive.Index)
		assert.EqualValues(t, 3, archive.Version)
		action := archive.Value.GetArchiveChatAction()
		assert.True(t, action.GetArchived())
		assert.Equal(t, at.Unix(), action.GetMessageRange().GetLastMessageTimestamp())
		require.Len(t, action.GetMessageRange().GetMessages(), 1)
		key := action.GetMessageRange().GetMessages()[0].GetKey()
		assert.Equal(t, lid.String(), key.GetRemoteJID())
		assert.Equal(t, "ABC", key.GetID())
		assert.False(t, key.GetFromMe())
		assert.Nil(t, key.Participant)
		assert.Equal(t, []string{appstate.IndexPin, lid.String()}, patch.Mutations[1].Index)
	})

	t.Run("unarchive is a single mutation and needs no message", func(t *testing.T) {
		before := time.Now().Unix()
		patch := BuildArchiveChat(lid, false, nil)

		require.Len(t, patch.Mutations, 1)
		action := patch.Mutations[0].Value.GetArchiveChatAction()
		assert.False(t, action.GetArchived())
		assert.Empty(t, action.GetMessageRange().GetMessages())
		assert.GreaterOrEqual(t, action.GetMessageRange().GetLastMessageTimestamp(), before)
	})

	t.Run("without a last message the range has no key", func(t *testing.T) {
		for _, empty := range []*storage.StoredMessage{nil, {}} {
			patch := BuildArchiveChat(lid, true, empty)

			action := patch.Mutations[0].Value.GetArchiveChatAction()
			assert.True(t, action.GetArchived())
			assert.Empty(t, action.GetMessageRange().GetMessages())
		}
	})

	t.Run("a group message key carries the participant", func(t *testing.T) {
		group := types.NewJID("120363000000000000", types.GroupServer)
		member := types.NewADJID("5511999990000", 0, 12)
		patch := BuildArchiveChat(group, true, storedMessage(group, "XYZ", false, true, member, at))

		key := patch.Mutations[0].Value.GetArchiveChatAction().GetMessageRange().GetMessages()[0].GetKey()
		assert.Equal(t, group.String(), key.GetRemoteJID())
		assert.Equal(t, member.ToNonAD().String(), key.GetParticipant())
	})
}
