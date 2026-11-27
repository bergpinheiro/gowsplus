package storage

import (
	"time"

	"go.mau.fi/whatsmeow/types"
)

// ChatArchive is what the phone says about an archived chat.
type ChatArchive struct {
	JID      types.JID
	Archived bool
	// RangeTimestamp is the last message the archive covers, a newer one takes the chat out of the archive
	RangeTimestamp time.Time
	Timestamp      time.Time
}

type ChatArchiveStorage interface {
	// UpsertChatArchive keeps the newest change of a chat
	UpsertChatArchive(archive *ChatArchive) error
	// GetChatArchive returns nil when the chat is not known
	GetChatArchive(jid types.JID) (*ChatArchive, error)
}

// Setting is an account setting sent by the phone.
type Setting struct {
	Name      string
	Value     string
	Timestamp time.Time
}

type SettingStorage interface {
	// UpsertSetting keeps the newest change of a setting
	UpsertSetting(setting *Setting) error
	// GetSetting returns nil when the setting is not known
	GetSetting(name string) (*Setting, error)
}
