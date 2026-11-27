package gows

import (
	"context"
	"errors"
	"time"

	"github.com/devlikeapro/gows/storage"
	"go.mau.fi/whatsmeow/appstate"
	"go.mau.fi/whatsmeow/proto/waCommon"
	"go.mau.fi/whatsmeow/types"
	"google.golang.org/protobuf/proto"
)

var ErrChatNotArchivable = errors.New("only chats with a contact or a group can be archived")

type lidResolver interface {
	GetLIDForPN(ctx context.Context, pn types.JID) (types.JID, error)
}

// ChatIndexJID returns the JID the phone indexes the chat by, a phone number is swapped for its LID when known.
func ChatIndexJID(ctx context.Context, lids lidResolver, chat types.JID) (types.JID, error) {
	chat = chat.ToNonAD()
	switch chat.Server {
	case types.GroupServer, types.HiddenUserServer:
		return chat, nil
	case types.DefaultUserServer:
		if lids == nil {
			return chat, nil
		}
		lid, err := lids.GetLIDForPN(ctx, chat)
		if err != nil {
			return types.EmptyJID, err
		}
		if lid.IsEmpty() {
			return chat, nil
		}
		return lid, nil
	default:
		return types.EmptyJID, ErrChatNotArchivable
	}
}

// BuildArchiveChat builds the patch that archives or unarchives a chat, the last message keeps a new one from undoing it.
func BuildArchiveChat(index types.JID, archive bool, last *storage.StoredMessage) appstate.PatchInfo {
	var timestamp time.Time
	var key *waCommon.MessageKey
	if last != nil && last.Message != nil {
		timestamp = last.Info.Timestamp
		key = &waCommon.MessageKey{
			RemoteJID: proto.String(index.String()),
			FromMe:    proto.Bool(last.Info.IsFromMe),
			ID:        proto.String(last.Info.ID),
		}
		if last.Info.IsGroup {
			key.Participant = proto.String(last.Info.Sender.ToNonAD().String())
		}
	}
	return appstate.BuildArchive(index, archive, timestamp, key)
}
