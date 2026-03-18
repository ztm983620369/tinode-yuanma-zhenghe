package main

import (
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/pocketbase/pocketbase/core"
)

const (
	tinodeTopicsCollection  = "tinode_topics"
	tinodeMembersCollection = "tinode_members"
	tinodeUserControlsCollection = "tinode_user_controls"
	tinodeMessagesCollection = "tinode_messages"
)

func ensureTinodePuppetSchema(app core.App) error {
	users, err := app.FindCollectionByNameOrId("users")
	if err != nil || users == nil {
		app.Logger().Warn("tinode: puppet schema skipped (missing auth collection 'users')")
		return nil
	}

	if err := ensureTinodeTopicsCollection(app, users.Id); err != nil {
		return err
	}
	if err := ensureTinodeMembersCollection(app, users.Id); err != nil {
		return err
	}
	if err := ensureTinodeUserControlsCollection(app, users.Id); err != nil {
		return err
	}
	if err := ensureTinodeMessagesCollection(app, users.Id); err != nil {
		return err
	}
	return nil
}

func ensureTinodeTopicsCollection(app core.App, usersCollectionID string) error {
	collection, err := app.FindCollectionByNameOrId(tinodeTopicsCollection)
	if err != nil || collection == nil {
		collection = core.NewBaseCollection(tinodeTopicsCollection)
	}

	changed := false

	changed = ensureTinodeLinkField(collection, &core.TextField{
		Name:        "topic_id",
		Required:    true,
		Min:         1,
		Max:         64,
		Pattern:     `^[A-Za-z0-9_-]+$`,
		Presentable: true,
	}) || changed

	changed = ensureTinodeLinkField(collection, &core.SelectField{
		Name:     "kind",
		Required: true,
		Values:   []string{"grp", "chn"},
		MaxSelect: 1,
	}) || changed

	changed = ensureTinodeLinkField(collection, &core.TextField{
		Name:     "name",
		Required: true,
		Min:      1,
		Max:      255,
	}) || changed

	if strings.TrimSpace(usersCollectionID) == "" {
		return errors.New("users collection id is required for tinode_topics.owner relation")
	}
	changed = ensureTinodeRelationField(collection, &core.RelationField{
		Name:         "owner",
		Required:     true,
		CollectionId: usersCollectionID,
		MinSelect:    1,
		MaxSelect:    1,
		Presentable:  true,
		CascadeDelete: false,
	}) || changed

	changed = ensureTinodeLinkField(collection, &core.JSONField{
		Name: "public_info",
	}) || changed

	changed = ensureTinodeLinkField(collection, &core.TextField{
		Name: "defacs",
		Max:  32,
		// Tinode AccessMode without ownership bit.
		Pattern: `^(?:[JRWPSAD]+|N)$`,
	}) || changed

	if collection.GetIndex("idx_unique_tinode_topics_topic_id") == "" {
		collection.AddIndex("idx_unique_tinode_topics_topic_id", true, "`topic_id`", "")
		changed = true
	}

	if !changed {
		return nil
	}

	if err := app.Save(collection); err != nil {
		return fmt.Errorf("failed to save collection %q: %w", tinodeTopicsCollection, err)
	}

	return nil
}

func ensureTinodeMembersCollection(app core.App, usersCollectionID string) error {
	topics, err := app.FindCollectionByNameOrId(tinodeTopicsCollection)
	if err != nil || topics == nil {
		return fmt.Errorf("missing required collection %q (create it first)", tinodeTopicsCollection)
	}

	collection, err := app.FindCollectionByNameOrId(tinodeMembersCollection)
	if err != nil || collection == nil {
		collection = core.NewBaseCollection(tinodeMembersCollection)
	}

	changed := false

	changed = ensureTinodeRelationField(collection, &core.RelationField{
		Name:         "topic",
		Required:     true,
		CollectionId: topics.Id,
		MinSelect:    1,
		MaxSelect:    1,
		Presentable:  true,
		CascadeDelete: true,
	}) || changed

	if strings.TrimSpace(usersCollectionID) == "" {
		return errors.New("users collection id is required for tinode_members.user relation")
	}
	changed = ensureTinodeRelationField(collection, &core.RelationField{
		Name:         "user",
		Required:     true,
		CollectionId: usersCollectionID,
		MinSelect:    1,
		MaxSelect:    1,
		Presentable:  true,
		CascadeDelete: true,
	}) || changed

	changed = ensureTinodeLinkField(collection, &core.TextField{
		Name:        "tinode_uid",
		Min:         11,
		Max:         32,
		Pattern:     `^[A-Za-z0-9_-]+$`,
		Presentable: true,
	}) || changed

	changed = ensureTinodeLinkField(collection, &core.SelectField{
		Name:     "role",
		Required: false,
		Values:   []string{"owner", "admin", "member", "muted", "readonly"},
		MaxSelect: 1,
	}) || changed

	changed = ensureTinodeLinkField(collection, &core.TextField{
		Name:     "given_mode",
		Required: true,
		Min:      1,
		Max:      32,
		Pattern:  `^(?:[JRWPSAD]+|N)$`,
	}) || changed

	if collection.GetIndex("idx_unique_tinode_members_topic_user") == "" {
		collection.AddIndex("idx_unique_tinode_members_topic_user", true, "`topic`, `user`", "")
		changed = true
	}
	if collection.GetIndex("idx_tinode_members_topic") == "" {
		collection.AddIndex("idx_tinode_members_topic", false, "`topic`", "")
		changed = true
	}
	if collection.GetIndex("idx_tinode_members_user") == "" {
		collection.AddIndex("idx_tinode_members_user", false, "`user`", "")
		changed = true
	}

	if !changed {
		return nil
	}

	if err := app.Save(collection); err != nil {
		return fmt.Errorf("failed to save collection %q: %w", tinodeMembersCollection, err)
	}

	return nil
}

func ensureTinodeUserControlsCollection(app core.App, usersCollectionID string) error {
	collection, err := app.FindCollectionByNameOrId(tinodeUserControlsCollection)
	if err != nil || collection == nil {
		collection = core.NewBaseCollection(tinodeUserControlsCollection)
	}

	changed := false

	changed = ensureTinodeRelationField(collection, &core.RelationField{
		Name:         "user",
		Required:     true,
		CollectionId: usersCollectionID,
		MinSelect:    1,
		MaxSelect:    1,
		Presentable:  true,
		CascadeDelete: true,
	}) || changed

	changed = ensureTinodeLinkField(collection, &core.TextField{
		Name:        "tinode_uid",
		Min:         11,
		Max:         32,
		Pattern:     `^[A-Za-z0-9_-]+$`,
		Presentable: true,
	}) || changed

	changed = ensureTinodeLinkField(collection, &core.TextField{
		Name:        "tinode_user_id",
		Min:         14,
		Max:         35,
		Pattern:     `^usr[A-Za-z0-9_-]+$`,
		Presentable: true,
	}) || changed

	changed = ensureTinodeLinkField(collection, &core.SelectField{
		Name:      "desired_state",
		Required:  true,
		Values:    []string{"ok", "susp"},
		MaxSelect: 1,
	}) || changed

	changed = ensureTinodeLinkField(collection, &core.SelectField{
		Name:      "applied_state",
		Required:  false,
		Values:    []string{"ok", "susp"},
		MaxSelect: 1,
	}) || changed

	changed = ensureTinodeLinkField(collection, &core.TextField{
		Name: "applied_at",
		Max:  64,
	}) || changed

	changed = ensureTinodeLinkField(collection, &core.TextField{
		Name: "notes",
		Max:  5000,
	}) || changed

	changed = ensureTinodeLinkField(collection, &core.TextField{
		Name: "last_error",
		Max:  5000,
	}) || changed

	if collection.GetIndex("idx_unique_tinode_user_controls_user") == "" {
		collection.AddIndex("idx_unique_tinode_user_controls_user", true, "`user`", "")
		changed = true
	}
	if collection.GetIndex("idx_unique_tinode_user_controls_uid") == "" {
		collection.AddIndex("idx_unique_tinode_user_controls_uid", true, "`tinode_uid`", "")
		changed = true
	}

	if !changed {
		return nil
	}

	if err := app.Save(collection); err != nil {
		return fmt.Errorf("failed to save collection %q: %w", tinodeUserControlsCollection, err)
	}

	return nil
}

func ensureTinodeMessagesCollection(app core.App, usersCollectionID string) error {
	topics, err := app.FindCollectionByNameOrId(tinodeTopicsCollection)
	if err != nil || topics == nil {
		return fmt.Errorf("missing required collection %q (create it first)", tinodeTopicsCollection)
	}

	collection, err := app.FindCollectionByNameOrId(tinodeMessagesCollection)
	if err != nil || collection == nil {
		collection = core.NewBaseCollection(tinodeMessagesCollection)
	}

	changed := false

	changed = ensureTinodeRelationField(collection, &core.RelationField{
		Name:         "topic",
		Required:     true,
		CollectionId: topics.Id,
		MinSelect:    1,
		MaxSelect:    1,
		Presentable:  true,
		CascadeDelete: true,
	}) || changed

	changed = ensureTinodeLinkField(collection, &core.TextField{
		Name:        "topic_id",
		Min:         1,
		Max:         64,
		Pattern:     `^[A-Za-z0-9_-]+$`,
		Presentable: true,
	}) || changed

	changed = ensureTinodeRelationField(collection, &core.RelationField{
		Name:         "from_user",
		CollectionId: usersCollectionID,
		MinSelect:    0,
		MaxSelect:    1,
		Presentable:  true,
		CascadeDelete: false,
	}) || changed

	changed = ensureTinodeLinkField(collection, &core.JSONField{
		Name:     "content",
		Required: true,
	}) || changed

	changed = ensureTinodeLinkField(collection, &core.JSONField{
		Name: "head",
	}) || changed

	changed = ensureTinodeLinkField(collection, &core.BoolField{
		Name: "no_echo",
	}) || changed

	changed = ensureTinodeLinkField(collection, &core.TextField{
		Name: "notes",
		Max:  5000,
	}) || changed

	if collection.GetIndex("idx_tinode_messages_topic") == "" {
		collection.AddIndex("idx_tinode_messages_topic", false, "`topic`", "")
		changed = true
	}
	if collection.GetIndex("idx_tinode_messages_from_user") == "" {
		collection.AddIndex("idx_tinode_messages_from_user", false, "`from_user`", "")
		changed = true
	}

	if !changed {
		return nil
	}

	if err := app.Save(collection); err != nil {
		return fmt.Errorf("failed to save collection %q: %w", tinodeMessagesCollection, err)
	}

	return nil
}

func ensureTinodeRelationField(collection *core.Collection, field *core.RelationField) bool {
	existing := collection.Fields.GetByName(field.GetName())
	if existing == nil {
		collection.Fields.Add(field)
		return true
	}

	rel, ok := existing.(*core.RelationField)
	if !ok {
		return false
	}

	changed := false
	if rel.CollectionId != field.CollectionId {
		rel.CollectionId = field.CollectionId
		changed = true
	}
	if rel.CascadeDelete != field.CascadeDelete {
		rel.CascadeDelete = field.CascadeDelete
		changed = true
	}
	if rel.Required != field.Required {
		rel.Required = field.Required
		changed = true
	}
	if rel.MinSelect != field.MinSelect {
		rel.MinSelect = field.MinSelect
		changed = true
	}
	if rel.MaxSelect != field.MaxSelect {
		rel.MaxSelect = field.MaxSelect
		changed = true
	}
	if rel.Presentable != field.Presentable {
		rel.Presentable = field.Presentable
		changed = true
	}
	return changed
}

func backfillTinodeUserControlApplyState(app core.App) error {
	records, err := app.FindAllRecords(tinodeUserControlsCollection)
	if err != nil {
		return err
	}

	now := time.Now().UTC().Round(time.Millisecond).Format(time.RFC3339Nano)
	for _, record := range records {
		if record == nil {
			continue
		}
		desired := strings.TrimSpace(record.GetString("desired_state"))
		applied := strings.TrimSpace(record.GetString("applied_state"))
		if desired == "" || applied != "" {
			continue
		}

		record.Set("applied_state", desired)
		if strings.TrimSpace(record.GetString("applied_at")) == "" {
			record.Set("applied_at", now)
		}
		record.Set("last_error", "")
		if err := app.Save(record); err != nil {
			return err
		}
	}
	return nil
}
