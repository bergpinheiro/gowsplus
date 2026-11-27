package sqlstorage

import (
	"encoding/json"
	"errors"
	"time"

	sq "github.com/Masterminds/squirrel"
	"github.com/devlikeapro/gows/storage"
	"go.mau.fi/whatsmeow/types"
)

var ChatArchiveTable = Table{
	Name: "gows_chat_archive",
	Columns: []string{
		"jid",
		"archived",
		"range_timestamp",
		"timestamp",
		"data",
	},
	DataField: "data",
	OnConflict: []string{
		"jid",
	},
	UpdateOnConflict: []string{
		"archived",
		"range_timestamp",
		"timestamp",
		"data",
	},
	// Last write wins - changes can arrive out of order
	UpdateOnConflictWhere: "EXCLUDED.timestamp >= gows_chat_archive.timestamp",
}

var SettingTable = Table{
	Name: "gows_setting",
	Columns: []string{
		"name",
		"timestamp",
		"data",
	},
	DataField: "data",
	OnConflict: []string{
		"name",
	},
	UpdateOnConflict: []string{
		"timestamp",
		"data",
	},
	UpdateOnConflictWhere: "EXCLUDED.timestamp >= gows_setting.timestamp",
}

func unixTime(seconds int64) time.Time {
	return time.Unix(seconds, 0)
}

type chatArchiveRow struct {
	JID            string `json:"jid"`
	Archived       bool   `json:"archived"`
	RangeTimestamp int64  `json:"range_timestamp"`
	Timestamp      int64  `json:"timestamp"`
}

type ChatArchiveMapper struct{}

var _ Mapper[storage.ChatArchive] = (*ChatArchiveMapper)(nil)
var chatArchiveMapper = &ChatArchiveMapper{}

func (f *ChatArchiveMapper) ToFields(entity *storage.ChatArchive) map[string]interface{} {
	return map[string]interface{}{
		"jid":             entity.JID.String(),
		"archived":        entity.Archived,
		"range_timestamp": entity.RangeTimestamp.Unix(),
		"timestamp":       entity.Timestamp.Unix(),
	}
}

func (f *ChatArchiveMapper) Marshal(entity *storage.ChatArchive) ([]byte, error) {
	return json.Marshal(chatArchiveRow{
		JID:            entity.JID.String(),
		Archived:       entity.Archived,
		RangeTimestamp: entity.RangeTimestamp.Unix(),
		Timestamp:      entity.Timestamp.Unix(),
	})
}

func (f *ChatArchiveMapper) Unmarshal(data []byte, entity *storage.ChatArchive) error {
	var row chatArchiveRow
	if err := json.Unmarshal(data, &row); err != nil {
		return err
	}
	jid, err := types.ParseJID(row.JID)
	if err != nil {
		return err
	}
	entity.JID = jid
	entity.Archived = row.Archived
	entity.RangeTimestamp = unixTime(row.RangeTimestamp)
	entity.Timestamp = unixTime(row.Timestamp)
	return nil
}

type SqlChatArchiveStore struct {
	*EntityRepository[storage.ChatArchive]
}

var _ storage.ChatArchiveStorage = (*SqlChatArchiveStore)(nil)

func (gc *GContainer) NewChatArchiveStorage() *SqlChatArchiveStore {
	return &SqlChatArchiveStore{
		NewEntityRepository[storage.ChatArchive](gc.db, ChatArchiveTable, chatArchiveMapper),
	}
}

func (s SqlChatArchiveStore) UpsertChatArchive(archive *storage.ChatArchive) error {
	return s.UpsertOne(archive)
}

func (s SqlChatArchiveStore) GetChatArchive(jid types.JID) (*storage.ChatArchive, error) {
	archive, err := s.GetBy([]sq.Sqlizer{sq.Eq{"jid": jid.String()}})
	if errors.Is(err, storage.ErrNotFound) {
		return nil, nil
	}
	return archive, err
}

type settingRow struct {
	Name      string `json:"name"`
	Value     string `json:"value"`
	Timestamp int64  `json:"timestamp"`
}

type SettingMapper struct{}

var _ Mapper[storage.Setting] = (*SettingMapper)(nil)
var settingMapper = &SettingMapper{}

func (f *SettingMapper) ToFields(entity *storage.Setting) map[string]interface{} {
	return map[string]interface{}{
		"name":      entity.Name,
		"timestamp": entity.Timestamp.Unix(),
	}
}

func (f *SettingMapper) Marshal(entity *storage.Setting) ([]byte, error) {
	return json.Marshal(settingRow{
		Name:      entity.Name,
		Value:     entity.Value,
		Timestamp: entity.Timestamp.Unix(),
	})
}

func (f *SettingMapper) Unmarshal(data []byte, entity *storage.Setting) error {
	var row settingRow
	if err := json.Unmarshal(data, &row); err != nil {
		return err
	}
	entity.Name = row.Name
	entity.Value = row.Value
	entity.Timestamp = unixTime(row.Timestamp)
	return nil
}

type SqlSettingStore struct {
	*EntityRepository[storage.Setting]
}

var _ storage.SettingStorage = (*SqlSettingStore)(nil)

func (gc *GContainer) NewSettingStorage() *SqlSettingStore {
	return &SqlSettingStore{
		NewEntityRepository[storage.Setting](gc.db, SettingTable, settingMapper),
	}
}

func (s SqlSettingStore) UpsertSetting(setting *storage.Setting) error {
	return s.UpsertOne(setting)
}

func (s SqlSettingStore) GetSetting(name string) (*storage.Setting, error) {
	setting, err := s.GetBy([]sq.Sqlizer{sq.Eq{"name": name}})
	if errors.Is(err, storage.ErrNotFound) {
		return nil, nil
	}
	return setting, err
}
