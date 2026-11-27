package sqlstorage

import (
	"path/filepath"
	"testing"
	"time"

	"github.com/devlikeapro/gows/storage"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mau.fi/whatsmeow/types"
	waLog "go.mau.fi/whatsmeow/util/log"
)

func newTestContainer(t *testing.T) *GContainer {
	t.Helper()
	container, err := New("sqlite3", "file:"+filepath.Join(t.TempDir(), "gows.db")+"?_foreign_keys=on", waLog.Noop)
	require.NoError(t, err)
	t.Cleanup(func() { container.Close() })
	return container
}

func TestChatArchiveStorage(t *testing.T) {
	store := newTestContainer(t).NewChatArchiveStorage()
	jid := types.NewJID("123456789", types.HiddenUserServer)
	archivedAt := time.Unix(1790000000, 0)

	t.Run("a chat that is not known is nil", func(t *testing.T) {
		archive, err := store.GetChatArchive(jid)
		require.NoError(t, err)
		assert.Nil(t, archive)
	})

	t.Run("it keeps what was stored", func(t *testing.T) {
		require.NoError(t, store.UpsertChatArchive(&storage.ChatArchive{
			JID: jid, Archived: true, RangeTimestamp: archivedAt, Timestamp: archivedAt,
		}))

		archive, err := store.GetChatArchive(jid)
		require.NoError(t, err)
		require.NotNil(t, archive)
		assert.Equal(t, jid, archive.JID)
		assert.True(t, archive.Archived)
		assert.Equal(t, archivedAt.Unix(), archive.RangeTimestamp.Unix())
		assert.Equal(t, archivedAt.Unix(), archive.Timestamp.Unix())
	})

	t.Run("a newer change wins and an older one does not", func(t *testing.T) {
		require.NoError(t, store.UpsertChatArchive(&storage.ChatArchive{
			JID: jid, Archived: false, RangeTimestamp: archivedAt, Timestamp: archivedAt.Add(time.Minute),
		}))
		require.NoError(t, store.UpsertChatArchive(&storage.ChatArchive{
			JID: jid, Archived: true, RangeTimestamp: archivedAt, Timestamp: archivedAt.Add(-time.Hour),
		}))

		archive, err := store.GetChatArchive(jid)
		require.NoError(t, err)
		assert.False(t, archive.Archived)
	})
}

func TestSettingStorage(t *testing.T) {
	store := newTestContainer(t).NewSettingStorage()
	at := time.Unix(1790000000, 0)

	setting, err := store.GetSetting("unarchive_chats")
	require.NoError(t, err)
	assert.Nil(t, setting)

	require.NoError(t, store.UpsertSetting(&storage.Setting{Name: "unarchive_chats", Value: "true", Timestamp: at}))
	require.NoError(t, store.UpsertSetting(&storage.Setting{Name: "unarchive_chats", Value: "false", Timestamp: at.Add(time.Minute)}))
	require.NoError(t, store.UpsertSetting(&storage.Setting{Name: "unarchive_chats", Value: "true", Timestamp: at.Add(-time.Hour)}))

	setting, err = store.GetSetting("unarchive_chats")
	require.NoError(t, err)
	require.NotNil(t, setting)
	assert.Equal(t, "false", setting.Value, "the newest change wins")
}
