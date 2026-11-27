package gows

import (
	"context"
	"strconv"
	"time"

	"github.com/devlikeapro/gows/storage"
	"go.mau.fi/whatsmeow/proto/waSyncAction"
	"go.mau.fi/whatsmeow/types"
	"go.mau.fi/whatsmeow/types/events"
	"google.golang.org/protobuf/proto"
)

// UnarchiveOnMessage turns on the chat.archive event for a chat a new message takes out of the archive.
// Set at startup in main (WAHA_GOWS_UNARCHIVE_ON_MESSAGE).
var UnarchiveOnMessage = true

const settingUnarchiveChats = "unarchive_chats"

// ShouldUnarchive tells if a new message takes the chat out of the archive, as the app does on its own.
// What is not known is not guessed: the chat, the setting and the range must all be known.
func ShouldUnarchive(archive *storage.ChatArchive, unarchiveChats *bool, messageAt time.Time) bool {
	if archive == nil || !archive.Archived || unarchiveChats == nil || !*unarchiveChats {
		return false
	}
	if archive.RangeTimestamp.Unix() <= 0 {
		return false
	}
	return messageAt.Unix() > archive.RangeTimestamp.Unix()
}

func isChatArchiveJID(jid types.JID) bool {
	return jid.User != "" && jid.User != "0"
}

func (st *StorageEventHandler) handleArchive(evt *events.Archive) {
	if !isChatArchiveJID(evt.JID) {
		return
	}
	st.archiveMu.Lock()
	defer st.archiveMu.Unlock()
	err := st.storage.ChatArchive.UpsertChatArchive(&storage.ChatArchive{
		JID:            evt.JID.ToNonAD(),
		Archived:       evt.Action.GetArchived(),
		RangeTimestamp: time.Unix(evt.Action.GetMessageRange().GetLastMessageTimestamp(), 0),
		Timestamp:      evt.Timestamp,
	})
	if err != nil {
		st.log.Errorf("Failed to store the archive state of %s: %v", evt.JID, err)
	}
}

func (st *StorageEventHandler) handleUnarchiveChatsSetting(evt *events.UnarchiveChatsSetting) {
	st.archiveMu.Lock()
	defer st.archiveMu.Unlock()
	err := st.storage.Settings.UpsertSetting(&storage.Setting{
		Name:      settingUnarchiveChats,
		Value:     strconv.FormatBool(evt.Action.GetUnarchiveChats()),
		Timestamp: evt.Timestamp,
	})
	if err != nil {
		st.log.Errorf("Failed to store the unarchive chats setting: %v", err)
	}
}

// unarchiveChatsSetting returns nil when the phone has not told the setting yet
func (st *StorageEventHandler) unarchiveChatsSetting() *bool {
	setting, err := st.storage.Settings.GetSetting(settingUnarchiveChats)
	if err != nil {
		st.log.Errorf("Failed to read the unarchive chats setting: %v", err)
		return nil
	}
	if setting == nil {
		return nil
	}
	value, err := strconv.ParseBool(setting.Value)
	if err != nil {
		return nil
	}
	return &value
}

// archiveKeys are the JIDs the archive state of a chat can be kept under, a 1:1 chat has a phone number and a LID.
func (st *StorageEventHandler) archiveKeys(chat types.JID) []types.JID {
	chat = chat.ToNonAD()
	keys := []types.JID{chat}
	lids := st.gows.Store.LIDs
	if lids == nil {
		return keys
	}
	var other types.JID
	var err error
	switch chat.Server {
	case types.DefaultUserServer:
		other, err = lids.GetLIDForPN(context.Background(), chat)
	case types.HiddenUserServer:
		other, err = lids.GetPNForLID(context.Background(), chat)
	}
	if err == nil && !other.IsEmpty() {
		keys = append(keys, other.ToNonAD())
	}
	return keys
}

// unarchiveOnMessage emits chat.archive for a chat the message takes out of the archive.
// The phone does not send an update for it, the chat only leaves the archive on its screen.
func (st *StorageEventHandler) unarchiveOnMessage(msg *events.Message) {
	if !UnarchiveOnMessage || !isRealMessage(msg) {
		return
	}
	st.archiveMu.Lock()
	defer st.archiveMu.Unlock()
	unarchiveChats := st.unarchiveChatsSetting()
	if unarchiveChats == nil || !*unarchiveChats {
		return
	}
	for _, key := range st.archiveKeys(msg.Info.Chat) {
		archive, err := st.storage.ChatArchive.GetChatArchive(key)
		if err != nil {
			st.log.Errorf("Failed to read the archive state of %s: %v", key, err)
			continue
		}
		if !ShouldUnarchive(archive, unarchiveChats, msg.Info.Timestamp) {
			continue
		}
		archive.Archived = false
		archive.Timestamp = msg.Info.Timestamp
		if err := st.storage.ChatArchive.UpsertChatArchive(archive); err != nil {
			st.log.Errorf("Failed to store the archive state of %s: %v", key, err)
			continue
		}
		st.gows.emitEvent(&events.Archive{
			JID:       key,
			Timestamp: msg.Info.Timestamp,
			Action:    &waSyncAction.ArchiveChatAction{Archived: proto.Bool(false)},
		})
		return
	}
}
