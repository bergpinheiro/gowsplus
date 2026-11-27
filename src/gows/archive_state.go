package gows

import (
	"strconv"
	"sync"
	"time"

	"github.com/devlikeapro/gows/storage"
	"go.mau.fi/whatsmeow/proto/waSyncAction"
	"go.mau.fi/whatsmeow/types"
	"go.mau.fi/whatsmeow/types/events"
	"google.golang.org/protobuf/proto"
)

// UnarchiveOnMessage is set at startup in main (WAHA_GOWS_UNARCHIVE_ON_MESSAGE)
var UnarchiveOnMessage = true

const settingUnarchiveChats = "unarchive_chats"

// archiveState keeps one event at a time reading, changing and storing the archive state of a chat
type archiveState struct {
	chatMu sync.Mutex
	// setting is read from the storage once, and again after the phone changes it
	settingMu     sync.Mutex
	settingLoaded bool
	setting       *bool
}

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

func isArchivableChat(chat types.JID) bool {
	switch chat.Server {
	case types.DefaultUserServer, types.HiddenUserServer, types.GroupServer:
		return true
	}
	return false
}

func (st *StorageEventHandler) archiveStored() bool {
	return st.storage.ChatArchive != nil && st.storage.Settings != nil
}

func (st *StorageEventHandler) handleArchive(evt *events.Archive) {
	if !isChatArchiveJID(evt.JID) || !st.archiveStored() {
		return
	}
	st.archive.chatMu.Lock()
	defer st.archive.chatMu.Unlock()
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
	if evt.Action == nil || !st.archiveStored() {
		return
	}
	st.archive.settingMu.Lock()
	defer st.archive.settingMu.Unlock()
	err := st.storage.Settings.UpsertSetting(&storage.Setting{
		Name:      settingUnarchiveChats,
		Value:     strconv.FormatBool(evt.Action.GetUnarchiveChats()),
		Timestamp: evt.Timestamp,
	})
	if err != nil {
		st.log.Errorf("Failed to store the unarchive chats setting: %v", err)
	}
	st.archive.settingLoaded = false
}

// unarchiveChatsSetting returns nil when the phone has not told the setting yet
func (st *StorageEventHandler) unarchiveChatsSetting() *bool {
	st.archive.settingMu.Lock()
	defer st.archive.settingMu.Unlock()
	if st.archive.settingLoaded {
		return st.archive.setting
	}
	setting, err := st.storage.Settings.GetSetting(settingUnarchiveChats)
	if err != nil {
		st.log.Errorf("Failed to read the unarchive chats setting: %v", err)
		return nil
	}
	st.archive.setting = nil
	if setting != nil {
		if value, err := strconv.ParseBool(setting.Value); err == nil {
			st.archive.setting = &value
		}
	}
	st.archive.settingLoaded = true
	return st.archive.setting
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
		other, err = lids.GetLIDForPN(st.gows.Context, chat)
	case types.HiddenUserServer:
		other, err = lids.GetPNForLID(st.gows.Context, chat)
	}
	if err != nil {
		st.log.Warnf("Failed to map %s to its LID or phone number for the archive state: %v", chat, err)
		return keys
	}
	if !other.IsEmpty() {
		keys = append(keys, other.ToNonAD())
	}
	return keys
}

// takeChatOutOfArchive stores that the message takes its chat out of the archive and returns the event for it, or nil
func (st *StorageEventHandler) takeChatOutOfArchive(msg *events.Message) *events.Archive {
	if !isArchivableChat(msg.Info.Chat) {
		return nil
	}
	unarchiveChats := st.unarchiveChatsSetting()
	if unarchiveChats == nil || !*unarchiveChats {
		return nil
	}
	st.archive.chatMu.Lock()
	defer st.archive.chatMu.Unlock()
	// The newest row decides, an old row kept under the other JID of the chat is not the chat state
	var latest *storage.ChatArchive
	for _, key := range st.archiveKeys(msg.Info.Chat) {
		archive, err := st.storage.ChatArchive.GetChatArchive(key)
		if err != nil {
			st.log.Errorf("Failed to read the archive state of %s: %v", key, err)
			continue
		}
		if archive != nil && (latest == nil || archive.Timestamp.After(latest.Timestamp)) {
			latest = archive
		}
	}
	if !ShouldUnarchive(latest, unarchiveChats, msg.Info.Timestamp) {
		return nil
	}
	// A change never goes back in time, the storage drops it when it is older than the stored one
	changedAt := msg.Info.Timestamp
	if changedAt.Before(latest.Timestamp) {
		changedAt = latest.Timestamp
	}
	latest.Archived = false
	latest.Timestamp = changedAt
	if err := st.storage.ChatArchive.UpsertChatArchive(latest); err != nil {
		st.log.Errorf("Failed to store the archive state of %s: %v", latest.JID, err)
		return nil
	}
	return &events.Archive{
		JID:       latest.JID,
		Timestamp: msg.Info.Timestamp,
		Action:    &waSyncAction.ArchiveChatAction{Archived: proto.Bool(false)},
	}
}

// unarchiveOnMessage emits chat.archive for a chat the message takes out of the archive.
func (st *StorageEventHandler) unarchiveOnMessage(msg *events.Message) {
	if !UnarchiveOnMessage || !isRealMessage(msg) || !st.archiveStored() {
		return
	}
	if evt := st.takeChatOutOfArchive(msg); evt != nil {
		st.gows.emitEvent(evt)
	}
}
