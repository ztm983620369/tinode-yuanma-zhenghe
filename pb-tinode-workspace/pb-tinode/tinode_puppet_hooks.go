package main

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"os"
	"strings"
	"sync/atomic"
	"time"

	"github.com/pocketbase/dbx"
	"github.com/pocketbase/pocketbase/core"
)

var tinodeUserControlsReconciling atomic.Bool

func registerTinodePuppetHooks(app core.App) {
	app.Cron().MustAdd("tinode-user-controls-reconcile", "*/1 * * * *", func() {
		if !tinodeUserControlsReconciling.CompareAndSwap(false, true) {
			return
		}
		defer tinodeUserControlsReconciling.Store(false)

		ctx, cancel := context.WithTimeout(context.Background(), 55*time.Second)
		defer cancel()

		if err := reconcileTinodeUserControls(ctx, app); err != nil {
			app.Logger().Error("tinode: user controls reconcile failed", "err", err)
		}
	})

	// If `users` auth collection is created after startup (fresh PB data dir),
	// create the puppet collections immediately.
	app.OnCollectionAfterCreateSuccess().BindFunc(func(e *core.CollectionEvent) error {
		if e.Collection != nil && strings.EqualFold(e.Collection.Name, "users") {
			if err := ensureTinodePuppetSchema(e.App); err != nil {
				e.App.Logger().Error("tinode: failed to ensure puppet schema after users collection create", "err", err)
			}
		}
		return e.Next()
	})

	app.OnRecordCreate(tinodeTopicsCollection).BindFunc(handleTinodeTopicsRecordCreate)
	app.OnRecordCreateExecute(tinodeTopicsCollection).BindFunc(handleTinodeTopicsRecordCreateExecute)
	app.OnRecordUpdate(tinodeTopicsCollection).BindFunc(handleTinodeTopicsRecordUpdate)
	app.OnRecordUpdateExecute(tinodeTopicsCollection).BindFunc(handleTinodeTopicsRecordUpdateExecute)
	app.OnRecordDeleteExecute(tinodeTopicsCollection).BindFunc(handleTinodeTopicsRecordDeleteExecute)

	app.OnRecordCreate(tinodeMembersCollection).BindFunc(handleTinodeMembersRecordCreate)
	app.OnRecordCreateExecute(tinodeMembersCollection).BindFunc(handleTinodeMembersRecordCreateExecute)
	app.OnRecordUpdate(tinodeMembersCollection).BindFunc(handleTinodeMembersRecordUpdate)
	app.OnRecordUpdateExecute(tinodeMembersCollection).BindFunc(handleTinodeMembersRecordUpdateExecute)
	app.OnRecordDeleteExecute(tinodeMembersCollection).BindFunc(handleTinodeMembersRecordDeleteExecute)

	app.OnRecordCreate(tinodeUserControlsCollection).BindFunc(handleTinodeUserControlsRecordCreate)
	app.OnRecordCreateExecute(tinodeUserControlsCollection).BindFunc(handleTinodeUserControlsRecordCreateExecute)
	app.OnRecordUpdate(tinodeUserControlsCollection).BindFunc(handleTinodeUserControlsRecordUpdate)
	app.OnRecordUpdateExecute(tinodeUserControlsCollection).BindFunc(handleTinodeUserControlsRecordUpdateExecute)
	app.OnRecordDeleteExecute(tinodeUserControlsCollection).BindFunc(handleTinodeUserControlsRecordDeleteExecute)

	app.OnRecordCreate(tinodeMessagesCollection).BindFunc(handleTinodeMessagesRecordCreate)
	app.OnRecordCreateExecute(tinodeMessagesCollection).BindFunc(handleTinodeMessagesRecordCreateExecute)
	app.OnRecordUpdate(tinodeMessagesCollection).BindFunc(handleTinodeMessagesRecordUpdate)
	app.OnRecordDelete(tinodeMessagesCollection).BindFunc(handleTinodeMessagesRecordDelete)
}

func handleTinodeTopicsRecordCreate(e *core.RecordEvent) error {
	record := e.Record
	if record == nil || record.Collection().Name != tinodeTopicsCollection {
		return e.Next()
	}

	// Apply defaults before validations.
	if strings.TrimSpace(record.GetString("kind")) == "" {
		record.Set("kind", "grp")
	}
	if strings.TrimSpace(record.GetString("defacs")) == "" {
		record.Set("defacs", "JRWPS")
	}
	if strings.TrimSpace(record.GetString("topic_id")) == "" {
		nonce, err := generateNonce(12)
		if err != nil {
			return err
		}
		record.Set("topic_id", "pending_"+nonce)
	}

	return e.Next()
}

func handleTinodeTopicsRecordCreateExecute(e *core.RecordEvent) error {
	record := e.Record
	if record == nil || record.Collection().Name != tinodeTopicsCollection {
		return e.Next()
	}

	ctx, cancel := context.WithTimeout(e.Context, 30*time.Second)
	defer cancel()

	topicID := strings.TrimSpace(record.GetString("topic_id"))
	kind := strings.ToLower(strings.TrimSpace(record.GetString("kind")))
	name := strings.TrimSpace(record.GetString("name"))

	if name == "" {
		return errors.New("tinode_topics.name is required")
	}

	client, err := tinodeLoginAsService(ctx, e.App)
	if err != nil {
		return err
	}
	defer client.Release()

	createdRemote := false
	if strings.HasPrefix(topicID, "pending_") {
		tinodeTopic := "new"
		if kind == "chn" {
			tinodeTopic = "nch"
		}

		set := map[string]any{
			"desc": map[string]any{
				"public": buildTinodeTopicPublic(record),
				"defacs": buildTinodeTopicDefacs(record),
			},
		}

		ctrl, err := client.sub(ctx, tinodeTopic, set)
		if err != nil {
			return err
		}
		if ctrl == nil || ctrl.Code != 200 || strings.TrimSpace(ctrl.Topic) == "" {
			return fmt.Errorf("tinode topic create failed: code=%d text=%q topic=%q", ctrl.Code, ctrl.Text, ctrl.Topic)
		}

		record.Set("topic_id", ctrl.Topic)
		createdRemote = true
		topicID = ctrl.Topic
	} else {
		// Imported existing topic: ensure it's attachable and align metadata.
		if ctrl, err := client.sub(ctx, topicID, nil); err != nil {
			return err
		} else if !isTinodeAttachOK(ctrl) {
			return fmt.Errorf("tinode attach failed: code=%d text=%q", ctrl.Code, ctrl.Text)
		}

		if ctrl, err := client.setDesc(ctx, topicID, map[string]any{
			"public": buildTinodeTopicPublic(record),
			"defacs": buildTinodeTopicDefacs(record),
		}); err != nil {
			return err
		} else if ctrl == nil || ctrl.Code != 200 {
			return fmt.Errorf("tinode set.desc failed: code=%d text=%q", ctrl.Code, ctrl.Text)
		}
	}

	if err := e.Next(); err != nil {
		if createdRemote {
			_ = tryDeleteTinodeTopic(ctx, e.App, topicID)
		}
		return err
	}

	// Optional: auto create owner membership row if missing.
	if strings.EqualFold(strings.TrimSpace(os.Getenv("TINODE_AUTO_OWNER_MEMBER")), "true") {
		_ = ensureOwnerMemberRecord(ctx, e.App, record)
	}

	return nil
}

func handleTinodeTopicsRecordUpdate(e *core.RecordEvent) error {
	record := e.Record
	if record == nil || record.Collection().Name != tinodeTopicsCollection {
		return e.Next()
	}

	// Apply defaults before validations.
	if strings.TrimSpace(record.GetString("kind")) == "" {
		record.Set("kind", "grp")
	}
	if strings.TrimSpace(record.GetString("defacs")) == "" {
		record.Set("defacs", "JRWPS")
	}

	return e.Next()
}

func handleTinodeTopicsRecordUpdateExecute(e *core.RecordEvent) error {
	record := e.Record
	if record == nil || record.Collection().Name != tinodeTopicsCollection {
		return e.Next()
	}

	topicID := strings.TrimSpace(record.GetString("topic_id"))
	if topicID == "" || strings.HasPrefix(topicID, "pending_") {
		return errors.New("tinode_topics.topic_id is not provisioned")
	}

	orig := record.Original()

	ctx, cancel := context.WithTimeout(e.Context, 30*time.Second)
	defer cancel()

	client, err := tinodeLoginAsService(ctx, e.App)
	if err != nil {
		return err
	}
	defer client.Release()

	if ctrl, err := client.sub(ctx, topicID, nil); err != nil {
		return err
	} else if !isTinodeAttachOK(ctrl) {
		return fmt.Errorf("tinode attach failed: code=%d text=%q", ctrl.Code, ctrl.Text)
	}

	newDesc := map[string]any{
		"public": buildTinodeTopicPublic(record),
		"defacs": buildTinodeTopicDefacs(record),
	}

	if ctrl, err := client.setDesc(ctx, topicID, newDesc); err != nil {
		return err
	} else if ctrl == nil || ctrl.Code != 200 {
		return fmt.Errorf("tinode set.desc failed: code=%d text=%q", ctrl.Code, ctrl.Text)
	}

	rollbackOwnerMemberships := func() error { return nil }
	oldOwnerID := strings.TrimSpace(orig.GetString("owner"))
	newOwnerID := strings.TrimSpace(record.GetString("owner"))
	if oldOwnerID != newOwnerID && newOwnerID != "" {
		var err error
		rollbackOwnerMemberships, err = syncBusinessOwnerMemberships(ctx, e.App, record.Id, oldOwnerID, newOwnerID)
		if err != nil {
			return err
		}
	}

	if err := e.Next(); err != nil {
		// Best-effort rollback to original desc.
		_, _ = client.setDesc(ctx, topicID, map[string]any{
			"public": buildTinodeTopicPublic(orig),
			"defacs": buildTinodeTopicDefacs(orig),
		})
		_ = rollbackOwnerMemberships()
		return err
	}

	return nil
}

func handleTinodeTopicsRecordDeleteExecute(e *core.RecordEvent) error {
	record := e.Record
	if record == nil || record.Collection().Name != tinodeTopicsCollection {
		return e.Next()
	}

	topicID := strings.TrimSpace(record.GetString("topic_id"))
	if topicID == "" || strings.HasPrefix(topicID, "pending_") {
		return e.Next()
	}

	ctx, cancel := context.WithTimeout(e.Context, 30*time.Second)
	defer cancel()

	client, err := tinodeLoginAsService(ctx, e.App)
	if err != nil {
		return err
	}
	defer client.Release()

	if ctrl, err := client.sub(ctx, topicID, nil); err != nil {
		return err
	} else if !isTinodeAttachOK(ctrl) {
		return fmt.Errorf("tinode attach failed: code=%d text=%q", ctrl.Code, ctrl.Text)
	}

	if ctrl, err := client.delTopic(ctx, topicID); err != nil {
		return err
	} else if ctrl == nil || ctrl.Code != 200 {
		return fmt.Errorf("tinode del.topic failed: code=%d text=%q", ctrl.Code, ctrl.Text)
	}

	return e.Next()
}

func handleTinodeMembersRecordCreate(e *core.RecordEvent) error {
	record := e.Record
	if record == nil || record.Collection().Name != tinodeMembersCollection {
		return e.Next()
	}

	applyTinodeMemberDefaults(record)
	return e.Next()
}

func handleTinodeMembersRecordCreateExecute(e *core.RecordEvent) error {
	record := e.Record
	if record == nil || record.Collection().Name != tinodeMembersCollection {
		return e.Next()
	}

	ctx, cancel := context.WithTimeout(e.Context, 30*time.Second)
	defer cancel()

	topicID, err := resolveTinodeTopicID(ctx, e.App, record.GetString("topic"))
	if err != nil {
		return err
	}

	userID, uid, err := resolveTinodeUserIDForMemberRecord(ctx, e.App, record)
	if err != nil {
		return err
	}

	if strings.TrimSpace(record.GetString("tinode_uid")) == "" && uid != "" {
		record.Set("tinode_uid", uid)
	}

	givenMode := strings.TrimSpace(record.GetString("given_mode"))
	if givenMode == "" {
		return errors.New("tinode_members.given_mode is required")
	}

	client, err := tinodeLoginAsService(ctx, e.App)
	if err != nil {
		return err
	}
	defer client.Release()

	// Attach before ACL operations.
	if ctrl, err := client.sub(ctx, topicID, nil); err != nil {
		return err
	} else if !isTinodeAttachOK(ctrl) {
		return fmt.Errorf("tinode attach failed: code=%d text=%q", ctrl.Code, ctrl.Text)
	}

	if ctrl, err := client.setSubGiven(ctx, topicID, userID, givenMode); err != nil {
		return err
	} else if ctrl == nil || ctrl.Code != 200 {
		return fmt.Errorf("tinode set.sub failed: code=%d text=%q", ctrl.Code, ctrl.Text)
	}

	if err := e.Next(); err != nil {
		// Rollback: remove subscription.
		_, _ = client.delSub(ctx, topicID, userID)
		return err
	}

	return nil
}

func handleTinodeMembersRecordUpdate(e *core.RecordEvent) error {
	record := e.Record
	if record == nil || record.Collection().Name != tinodeMembersCollection {
		return e.Next()
	}

	applyTinodeMemberDefaults(record)
	return e.Next()
}

func handleTinodeMembersRecordUpdateExecute(e *core.RecordEvent) error {
	record := e.Record
	if record == nil || record.Collection().Name != tinodeMembersCollection {
		return e.Next()
	}

	orig := record.Original()

	ctx, cancel := context.WithTimeout(e.Context, 30*time.Second)
	defer cancel()

	oldTopicID, err := resolveTinodeTopicID(ctx, e.App, orig.GetString("topic"))
	if err != nil {
		return err
	}
	newTopicID, err := resolveTinodeTopicID(ctx, e.App, record.GetString("topic"))
	if err != nil {
		return err
	}

	oldUserID, _, err := resolveTinodeUserIDForMemberRecord(ctx, e.App, orig)
	if err != nil {
		return err
	}
	newUserID, newUID, err := resolveTinodeUserIDForMemberRecord(ctx, e.App, record)
	if err != nil {
		return err
	}

	if strings.TrimSpace(record.GetString("tinode_uid")) == "" && newUID != "" {
		record.Set("tinode_uid", newUID)
	}

	oldMode := strings.TrimSpace(orig.GetString("given_mode"))
	newMode := strings.TrimSpace(record.GetString("given_mode"))
	if newMode == "" {
		return errors.New("tinode_members.given_mode is required")
	}

	if oldTopicID == newTopicID && oldUserID == newUserID && oldMode == newMode {
		return e.Next()
	}

	client, err := tinodeLoginAsService(ctx, e.App)
	if err != nil {
		return err
	}
	defer client.Release()

	apply := func(topicID, userID, mode string) error {
		if ctrl, err := client.sub(ctx, topicID, nil); err != nil {
			return err
		} else if !isTinodeAttachOK(ctrl) {
			return fmt.Errorf("tinode attach failed: code=%d text=%q", ctrl.Code, ctrl.Text)
		}
		if ctrl, err := client.setSubGiven(ctx, topicID, userID, mode); err != nil {
			return err
		} else if ctrl == nil || ctrl.Code != 200 {
			return fmt.Errorf("tinode set.sub failed: code=%d text=%q", ctrl.Code, ctrl.Text)
		}
		return nil
	}

	remove := func(topicID, userID string) error {
		if ctrl, err := client.sub(ctx, topicID, nil); err != nil {
			return err
		} else if !isTinodeAttachOK(ctrl) {
			return fmt.Errorf("tinode attach failed: code=%d text=%q", ctrl.Code, ctrl.Text)
		}
		if ctrl, err := client.delSub(ctx, topicID, userID); err != nil {
			return err
		} else if ctrl == nil || ctrl.Code != 200 {
			return fmt.Errorf("tinode del.sub failed: code=%d text=%q", ctrl.Code, ctrl.Text)
		}
		return nil
	}

	if oldTopicID != newTopicID || oldUserID != newUserID {
		if err := remove(oldTopicID, oldUserID); err != nil {
			return err
		}
		if err := apply(newTopicID, newUserID, newMode); err != nil {
			_ = apply(oldTopicID, oldUserID, oldMode)
			return err
		}
	} else {
		if err := apply(newTopicID, newUserID, newMode); err != nil {
			return err
		}
	}

	if err := e.Next(); err != nil {
		// Best-effort rollback.
		_ = remove(newTopicID, newUserID)
		_ = apply(oldTopicID, oldUserID, oldMode)
		return err
	}

	return nil
}

func handleTinodeMembersRecordDeleteExecute(e *core.RecordEvent) error {
	record := e.Record
	if record == nil || record.Collection().Name != tinodeMembersCollection {
		return e.Next()
	}

	ctx, cancel := context.WithTimeout(e.Context, 30*time.Second)
	defer cancel()

	topicID, err := resolveTinodeTopicID(ctx, e.App, record.GetString("topic"))
	if err != nil {
		// Topic is already gone (for example due to cascade delete from tinode_topics).
		if strings.Contains(strings.ToLower(err.Error()), "not found") || strings.Contains(strings.ToLower(err.Error()), "missing topic_id") {
			return e.Next()
		}
		return err
	}

	userID, _, err := resolveTinodeUserIDForMemberRecord(ctx, e.App, record)
	if err != nil {
		return err
	}

	mode := strings.TrimSpace(record.GetString("given_mode"))
	if mode == "" {
		mode = "JRWPS"
	}

	client, err := tinodeLoginAsService(ctx, e.App)
	if err != nil {
		return err
	}
	defer client.Release()

	if ctrl, err := client.sub(ctx, topicID, nil); err != nil {
		return err
	} else if !isTinodeAttachOK(ctrl) {
		return fmt.Errorf("tinode attach failed: code=%d text=%q", ctrl.Code, ctrl.Text)
	}

	if ctrl, err := client.delSub(ctx, topicID, userID); err != nil {
		if strings.Contains(strings.ToLower(err.Error()), "not found") {
			return e.Next()
		}
		return err
	} else if ctrl == nil || ctrl.Code != 200 {
		if ctrl != nil && ctrl.Code == 404 {
			return e.Next()
		}
		return fmt.Errorf("tinode del.sub failed: code=%d text=%q", ctrl.Code, ctrl.Text)
	}

	if err := e.Next(); err != nil {
		// Best-effort rollback.
		_, _ = client.setSubGiven(ctx, topicID, userID, mode)
		return err
	}

	return nil
}

func applyTinodeMemberDefaults(record *core.Record) {
	if record == nil {
		return
	}
	role := strings.ToLower(strings.TrimSpace(record.GetString("role")))
	mode := strings.TrimSpace(record.GetString("given_mode"))

	if role == "" {
		role = "member"
		record.Set("role", role)
	}

	if mode == "" {
		record.Set("given_mode", tinodeGivenModeFromRole(role))
	}
}

func tinodeGivenModeFromRole(role string) string {
	switch strings.ToLower(strings.TrimSpace(role)) {
	case "owner", "admin":
		return "JRWPAS"
	case "muted":
		return "JRPS"
	case "readonly":
		return "JR"
	default:
		return "JRWPS"
	}
}

func resolveTinodeTopicID(ctx context.Context, app core.App, topicRecordID string) (string, error) {
	topicRecordID = strings.TrimSpace(topicRecordID)
	if topicRecordID == "" {
		return "", errors.New("tinode_members.topic is required")
	}

	topicRec, err := app.FindRecordById(tinodeTopicsCollection, topicRecordID)
	if err != nil {
		return "", fmt.Errorf("tinode topic record not found: %w", err)
	}

	topicID := strings.TrimSpace(topicRec.GetString("topic_id"))
	if topicID == "" || strings.HasPrefix(topicID, "pending_") {
		return "", errors.New("tinode topic is not provisioned yet (missing topic_id)")
	}

	return topicID, nil
}

func resolvePBUserRecord(ctx context.Context, app core.App, userRecordID string) (*core.Record, error) {
	userRecordID = strings.TrimSpace(userRecordID)
	if userRecordID == "" {
		return nil, errors.New("tinode_members.user is required")
	}

	users, err := app.FindCollectionByNameOrId("users")
	if err != nil || users == nil {
		return nil, errors.New("missing required auth collection 'users'")
	}

	rec, err := app.FindRecordById(users, userRecordID)
	if err != nil {
		return nil, fmt.Errorf("user record not found: %w", err)
	}
	return rec, nil
}

func resolveTinodeUserIDForMemberRecord(ctx context.Context, app core.App, memberRecord *core.Record) (userID string, uid string, err error) {
	if memberRecord == nil {
		return "", "", errors.New("missing tinode_members record")
	}

	if memberRecord != nil {
		uid = strings.TrimSpace(memberRecord.GetString("tinode_uid"))
		if strings.HasPrefix(uid, "usr") {
			uid = strings.TrimPrefix(uid, "usr")
		}
		if uid != "" {
			if err := validateTinodeUID(uid); err == nil {
				return "usr" + uid, uid, nil
			}
		}
	}

	userRecord, err := resolvePBUserRecord(ctx, app, memberRecord.GetString("user"))
	if err != nil {
		return "", "", err
	}

	userID, err = ensureTinodeUserIDForAuthRecord(ctx, app, userRecord)
	if err != nil {
		return "", "", err
	}

	if strings.HasPrefix(userID, "usr") {
		uid = strings.TrimPrefix(userID, "usr")
	}

	return userID, uid, nil
}

func buildTinodeTopicPublic(record *core.Record) map[string]any {
	public := map[string]any{}

	if record == nil {
		return public
	}

	name := strings.TrimSpace(record.GetString("name"))
	if name != "" {
		public["fn"] = name
	}

	// Allow arbitrary extra fields from public_info if it's an object.
	if raw := record.Get("public_info"); raw != nil {
		if m, ok := raw.(map[string]any); ok {
			for k, v := range m {
				if k == "" || v == nil {
					continue
				}
				// Keep "fn" controlled by name.
				if k == "fn" {
					continue
				}
				public[k] = v
			}
		}
	}

	return public
}

func buildTinodeTopicDefacs(record *core.Record) map[string]any {
	defacs := "JRWPS"
	if record != nil {
		if v := strings.TrimSpace(record.GetString("defacs")); v != "" {
			defacs = v
		}
	}
	return map[string]any{
		"auth": defacs,
		"anon": "N",
	}
}

func ensureOwnerMemberRecord(ctx context.Context, app core.App, topicRecord *core.Record) error {
	if app == nil || topicRecord == nil {
		return nil
	}
	if topicRecord.Collection().Name != tinodeTopicsCollection {
		return nil
	}

	ownerID := strings.TrimSpace(topicRecord.GetString("owner"))
	if ownerID == "" {
		return nil
	}

	members, err := app.FindCollectionByNameOrId(tinodeMembersCollection)
	if err != nil || members == nil {
		return nil
	}

	// Check if member row already exists.
	_, err = app.FindFirstRecordByFilter(
		members,
		"topic = {:topic} && user = {:user}",
		dbx.Params{"topic": topicRecord.Id, "user": ownerID},
	)
	if err == nil {
		return nil
	}

	member := core.NewRecord(members)
	member.Set("topic", topicRecord.Id)
	member.Set("user", ownerID)
	member.Set("role", "owner")
	member.Set("given_mode", tinodeGivenModeFromRole("owner"))

	syncCtx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()

	return app.SaveWithContext(syncCtx, member)
}

func syncBusinessOwnerMemberships(ctx context.Context, app core.App, topicRecordID, oldOwnerID, newOwnerID string) (func() error, error) {
	oldOwnerID = strings.TrimSpace(oldOwnerID)
	newOwnerID = strings.TrimSpace(newOwnerID)
	if topicRecordID == "" || newOwnerID == "" || oldOwnerID == newOwnerID {
		return func() error { return nil }, nil
	}

	collection, err := app.FindCollectionByNameOrId(tinodeMembersCollection)
	if err != nil {
		return nil, err
	}

	loadMember := func(userID string) (*core.Record, error) {
		if strings.TrimSpace(userID) == "" {
			return nil, nil
		}
		record, err := app.FindFirstRecordByFilter(
			collection,
			"topic = {:topic} && user = {:user}",
			dbx.Params{"topic": topicRecordID, "user": userID},
		)
		if err != nil && !errors.Is(err, sql.ErrNoRows) {
			return nil, err
		}
		if errors.Is(err, sql.ErrNoRows) {
			return nil, nil
		}
		return record, nil
	}

	oldMember, err := loadMember(oldOwnerID)
	if err != nil {
		return nil, err
	}
	newMember, err := loadMember(newOwnerID)
	if err != nil {
		return nil, err
	}

	var oldSnapshot *core.Record
	if oldMember != nil {
		oldSnapshot = oldMember.Clone()
	}
	var newSnapshot *core.Record
	if newMember != nil {
		newSnapshot = newMember.Clone()
	}
	createdNew := false

	if newMember == nil {
		newMember = core.NewRecord(collection)
		newMember.Set("topic", topicRecordID)
		newMember.Set("user", newOwnerID)
		createdNew = true
	}
	newMember.Set("role", "owner")
	newMember.Set("given_mode", tinodeGivenModeFromRole("owner"))
	if err := app.SaveWithContext(ctx, newMember); err != nil {
		return nil, err
	}

	if oldMember != nil && strings.EqualFold(strings.TrimSpace(oldMember.GetString("role")), "owner") {
		oldMember.Set("role", "admin")
		oldMember.Set("given_mode", tinodeGivenModeFromRole("admin"))
		if err := app.SaveWithContext(ctx, oldMember); err != nil {
			if createdNew {
				_ = app.DeleteWithContext(ctx, newMember)
			} else if newSnapshot != nil {
				_ = app.SaveWithContext(ctx, newSnapshot)
			}
			return nil, err
		}
	}

	return func() error {
		if createdNew {
			if err := app.DeleteWithContext(ctx, newMember); err != nil {
				return err
			}
		} else if newSnapshot != nil {
			if err := app.SaveWithContext(ctx, newSnapshot); err != nil {
				return err
			}
		}
		if oldSnapshot != nil {
			if err := app.SaveWithContext(ctx, oldSnapshot); err != nil {
				return err
			}
		}
		return nil
	}, nil
}

func tryDeleteTinodeTopic(ctx context.Context, app core.App, topicID string) error {
	topicID = strings.TrimSpace(topicID)
	if topicID == "" {
		return nil
	}

	client, err := tinodeLoginAsService(ctx, app)
	if err != nil {
		return err
	}
	defer client.Release()
	if ctrl, err := client.sub(ctx, topicID, nil); err != nil {
		return err
	} else if ctrl == nil || ctrl.Code != 200 {
		return nil
	}
	if ctrl, err := client.delTopic(ctx, topicID); err != nil {
		return err
	} else if ctrl == nil || ctrl.Code != 200 {
		return nil
	}
	return nil
}

func handleTinodeUserControlsRecordCreate(e *core.RecordEvent) error {
	record := e.Record
	if record == nil || record.Collection().Name != tinodeUserControlsCollection {
		return e.Next()
	}

	applyTinodeUserControlDefaults(record)
	return e.Next()
}

func handleTinodeUserControlsRecordCreateExecute(e *core.RecordEvent) error {
	record := e.Record
	if record == nil || record.Collection().Name != tinodeUserControlsCollection {
		return e.Next()
	}

	ctx, cancel := context.WithTimeout(e.Context, 30*time.Second)
	defer cancel()

	userID, uid, err := resolveTinodeUserControlUser(ctx, e.App, record)
	if err != nil {
		return err
	}

	record.Set("tinode_uid", uid)
	record.Set("tinode_user_id", userID)

	state := normalizeTinodeDesiredState(record.GetString("desired_state"))
	if err := applyTinodeUserState(ctx, e.App, userID, state); err != nil {
		return err
	}
	setTinodeUserControlApplyFields(record, state, nil)

	return e.Next()
}

func handleTinodeUserControlsRecordUpdate(e *core.RecordEvent) error {
	record := e.Record
	if record == nil || record.Collection().Name != tinodeUserControlsCollection {
		return e.Next()
	}

	applyTinodeUserControlDefaults(record)
	return e.Next()
}

func handleTinodeUserControlsRecordUpdateExecute(e *core.RecordEvent) error {
	record := e.Record
	if record == nil || record.Collection().Name != tinodeUserControlsCollection {
		return e.Next()
	}

	orig := record.Original()

	ctx, cancel := context.WithTimeout(e.Context, 30*time.Second)
	defer cancel()

	oldUserID, _, err := resolveTinodeUserControlUser(ctx, e.App, orig)
	if err != nil {
		return err
	}
	newUserID, newUID, err := resolveTinodeUserControlUser(ctx, e.App, record)
	if err != nil {
		return err
	}

	record.Set("tinode_uid", newUID)
	record.Set("tinode_user_id", newUserID)

	oldState := normalizeTinodeDesiredState(orig.GetString("desired_state"))
	newState := normalizeTinodeDesiredState(record.GetString("desired_state"))

	if oldUserID == newUserID && oldState == newState {
		return e.Next()
	}

	if oldUserID != newUserID {
		if err := applyTinodeUserState(ctx, e.App, oldUserID, "ok"); err != nil {
			return err
		}
	}

	if err := applyTinodeUserState(ctx, e.App, newUserID, newState); err != nil {
		persistTinodeUserControlApplyResult(ctx, e.App, record.Id, "", err)
		if oldUserID != newUserID {
			_ = applyTinodeUserState(ctx, e.App, oldUserID, oldState)
		}
		return err
	}
	setTinodeUserControlApplyFields(record, newState, nil)

	if err := e.Next(); err != nil {
		_ = applyTinodeUserState(ctx, e.App, newUserID, "ok")
		if oldUserID != newUserID || oldState != newState {
			_ = applyTinodeUserState(ctx, e.App, oldUserID, oldState)
		}
		return err
	}

	return nil
}

func handleTinodeUserControlsRecordDeleteExecute(e *core.RecordEvent) error {
	record := e.Record
	if record == nil || record.Collection().Name != tinodeUserControlsCollection {
		return e.Next()
	}

	state := normalizeTinodeDesiredState(record.GetString("desired_state"))
	if state != "ok" {
		return errors.New("tinode_user_controls with desired_state=susp must be restored to ok before delete")
	}

	return e.Next()
}

func applyTinodeUserControlDefaults(record *core.Record) {
	if record == nil {
		return
	}
	if normalizeTinodeDesiredState(record.GetString("desired_state")) == "" {
		record.Set("desired_state", "ok")
	}
}

func normalizeTinodeDesiredState(state string) string {
	switch strings.ToLower(strings.TrimSpace(state)) {
	case "susp":
		return "susp"
	case "ok", "":
		return "ok"
	default:
		return ""
	}
}

func resolveTinodeUserControlUser(ctx context.Context, app core.App, record *core.Record) (userID string, uid string, err error) {
	if record == nil {
		return "", "", errors.New("missing tinode_user_controls record")
	}

	if userID = strings.TrimSpace(record.GetString("tinode_user_id")); userID != "" {
		if strings.HasPrefix(userID, "usr") {
			uid = strings.TrimPrefix(userID, "usr")
			if err := validateTinodeUID(uid); err == nil {
				return userID, uid, nil
			}
		}
	}

	if uid = strings.TrimSpace(record.GetString("tinode_uid")); uid != "" {
		if strings.HasPrefix(uid, "usr") {
			uid = strings.TrimPrefix(uid, "usr")
		}
		if err := validateTinodeUID(uid); err == nil {
			return formatTinodeUserID(uid), uid, nil
		}
	}

	userRecord, err := resolvePBUserRecord(ctx, app, record.GetString("user"))
	if err != nil {
		return "", "", err
	}

	userID, err = findExistingTinodeUserIDForAuthRecord(app, userRecord)
	if err != nil {
		return "", "", err
	}
	if userID == "" {
		return "", "", nil
	}

	return userID, strings.TrimPrefix(userID, "usr"), nil
}

func applyTinodeUserState(ctx context.Context, app core.App, userID, state string) error {
	userID = strings.TrimSpace(userID)
	state = normalizeTinodeDesiredState(state)
	if userID == "" {
		return nil
	}
	if state == "" {
		return errors.New("invalid desired_state, expected ok|susp")
	}

	client, err := tinodeLoginAsService(ctx, app)
	if err != nil {
		return err
	}
	defer client.Release()

	ctrl, err := client.setAccountState(ctx, userID, state)
	if err != nil {
		return err
	}
	if ctrl == nil {
		return errors.New("tinode acc state change returned empty response")
	}
	if ctrl.Code != 200 && ctrl.Code != 304 {
		return fmt.Errorf("tinode acc state change failed: code=%d text=%q", ctrl.Code, ctrl.Text)
	}
	return nil
}

func reconcileTinodeUserControls(ctx context.Context, app core.App) error {
	collection, err := app.FindCollectionByNameOrId(tinodeUserControlsCollection)
	if err != nil || collection == nil {
		return nil
	}

	records, err := app.FindAllRecords(collection)
	if err != nil {
		return err
	}

	for _, record := range records {
		if record == nil {
			continue
		}

		userID, uid, err := resolveTinodeUserControlUser(ctx, app, record)
		if err != nil {
			app.Logger().Warn("tinode: failed to resolve user control target", "record", record.Id, "err", err)
			continue
		}

		updates := map[string]any{}
		if current := strings.TrimSpace(record.GetString("tinode_uid")); current != uid {
			updates["tinode_uid"] = uid
		}
		if current := strings.TrimSpace(record.GetString("tinode_user_id")); current != userID {
			updates["tinode_user_id"] = userID
		}

		desiredState := normalizeTinodeDesiredState(record.GetString("desired_state"))
		appliedState := normalizeTinodeDesiredState(record.GetString("applied_state"))
		appliedAt := parseTinodeControlTime(record.GetString("applied_at"))
		needsReapply := desiredState == "" || appliedState != desiredState || appliedAt.IsZero() || time.Since(appliedAt) > 15*time.Minute

		if len(updates) > 0 {
			if _, err := app.NonconcurrentDB().
				Update(collection.Name, updates, dbx.HashExp{"id": record.Id}).
				WithContext(ctx).
				Execute(); err != nil {
				app.Logger().Warn("tinode: failed to backfill user control metadata", "record", record.Id, "err", err)
			}
		}

		if !needsReapply {
			continue
		}

		if err := applyTinodeUserState(ctx, app, userID, desiredState); err != nil {
			persistTinodeUserControlApplyResult(ctx, app, record.Id, "", err)
			app.Logger().Warn("tinode: failed to reapply desired user state", "record", record.Id, "user", userID, "err", err)
			continue
		}
		persistTinodeUserControlApplyResult(ctx, app, record.Id, desiredState, nil)
	}

	return nil
}

func setTinodeUserControlApplyFields(record *core.Record, appliedState string, err error) {
	if record == nil {
		return
	}
	record.Set("last_error", "")
	if appliedState != "" {
		record.Set("applied_state", appliedState)
		record.Set("applied_at", time.Now().UTC().Round(time.Millisecond).Format(time.RFC3339Nano))
	}
	if err != nil {
		record.Set("last_error", err.Error())
	}
}

func persistTinodeUserControlApplyResult(ctx context.Context, app core.App, recordID, appliedState string, err error) {
	if strings.TrimSpace(recordID) == "" {
		return
	}

	updates := map[string]any{
		"last_error": "",
	}
	if appliedState != "" {
		updates["applied_state"] = appliedState
		updates["applied_at"] = time.Now().UTC().Round(time.Millisecond).Format(time.RFC3339Nano)
	}
	if err != nil {
		updates["last_error"] = err.Error()
	}

	if _, execErr := app.NonconcurrentDB().
		Update(tinodeUserControlsCollection, updates, dbx.HashExp{"id": recordID}).
		WithContext(ctx).
		Execute(); execErr != nil {
		app.Logger().Warn("tinode: failed to persist user control apply result", "record", recordID, "err", execErr)
	}
}

func parseTinodeControlTime(value string) time.Time {
	value = strings.TrimSpace(value)
	if value == "" {
		return time.Time{}
	}
	for _, layout := range []string{time.RFC3339Nano, time.RFC3339} {
		if parsed, err := time.Parse(layout, value); err == nil {
			return parsed
		}
	}
	return time.Time{}
}

func handleTinodeMessagesRecordCreate(e *core.RecordEvent) error {
	record := e.Record
	if record == nil || record.Collection().Name != tinodeMessagesCollection {
		return e.Next()
	}

	if record.Get("no_echo") == nil {
		record.Set("no_echo", true)
	}
	return e.Next()
}

func handleTinodeMessagesRecordCreateExecute(e *core.RecordEvent) error {
	record := e.Record
	if record == nil || record.Collection().Name != tinodeMessagesCollection {
		return e.Next()
	}

	ctx, cancel := context.WithTimeout(e.Context, 30*time.Second)
	defer cancel()

	topicID, err := resolveTinodeTopicID(ctx, e.App, record.GetString("topic"))
	if err != nil {
		return err
	}
	record.Set("topic_id", topicID)

	var asUser string
	if fromUser := strings.TrimSpace(record.GetString("from_user")); fromUser != "" {
		userRecord, err := resolvePBUserRecord(ctx, e.App, fromUser)
		if err != nil {
			return err
		}
		asUser, err = ensureTinodeUserIDForAuthRecord(ctx, e.App, userRecord)
		if err != nil {
			return err
		}
	}

	content := record.Get("content")
	if content == nil {
		return errors.New("tinode_messages.content is required")
	}

	var head map[string]any
	if raw := record.Get("head"); raw != nil {
		if val, ok := raw.(map[string]any); ok {
			head = val
		}
	}

	noEcho := record.GetBool("no_echo")

	client, err := tinodeLoginAsService(ctx, e.App)
	if err != nil {
		return err
	}
	defer client.Release()

	if ctrl, err := client.sub(ctx, topicID, nil); err != nil {
		return err
	} else if !isTinodeAttachOK(ctrl) {
		return fmt.Errorf("tinode attach failed: code=%d text=%q", ctrl.Code, ctrl.Text)
	}

	if ctrl, err := client.pub(ctx, topicID, content, head, noEcho, asUser); err != nil {
		return err
	} else if ctrl == nil || (ctrl.Code != 200 && ctrl.Code != 202) {
		return fmt.Errorf("tinode pub failed: code=%d text=%q", ctrl.Code, ctrl.Text)
	}

	return e.Next()
}

func handleTinodeMessagesRecordUpdate(e *core.RecordEvent) error {
	record := e.Record
	if record == nil || record.Collection().Name != tinodeMessagesCollection {
		return e.Next()
	}

	return errors.New("tinode_messages records are immutable; create a new message instead")
}

func handleTinodeMessagesRecordDelete(e *core.RecordEvent) error {
	record := e.Record
	if record == nil || record.Collection().Name != tinodeMessagesCollection {
		return e.Next()
	}
	return e.Next()
}
