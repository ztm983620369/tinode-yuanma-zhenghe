package main

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/pocketbase/dbx"
	"github.com/pocketbase/pocketbase/apis"
	"github.com/pocketbase/pocketbase/core"
	"github.com/pocketbase/pocketbase/tools/router"
)

const (
	envTinodePublicURL = "TINODE_PUBLIC_URL"
	envTinodeAPIKey    = "TINODE_API_KEY"

	envTinodeDefaultAuthCollection = "TINODE_DEFAULT_AUTH_COLLECTION"

	envTinodeServiceAuthCollection = "TINODE_SERVICE_AUTH_COLLECTION"
	envTinodeServiceEmail          = "TINODE_SERVICE_EMAIL"
	envTinodeServiceRecordID       = "TINODE_SERVICE_RECORD_ID"
	envTinodeServiceAuthLevel      = "TINODE_SERVICE_AUTH_LEVEL"

	defaultTinodePublicURL = "http://127.0.0.1:6060"
	defaultTinodeAPIKey    = "AQEAAAABAAD_rAp4DJh05a1HAwFT3A6K"
)

type tinodeCreateTopicRequest struct {
	Kind   string `json:"kind,omitempty"` // "grp" or "chn"
	Public any    `json:"public,omitempty"`
	Defacs *struct {
		Auth string `json:"auth,omitempty"`
		Anon string `json:"anon,omitempty"`
	} `json:"defacs,omitempty"`
	Tags []string `json:"tags,omitempty"`
}

type tinodeCreateTopicResponse struct {
	Topic string `json:"topic"`
}

type tinodeTopicPatchItem struct {
	TopicRef    string `json:"topic_ref,omitempty"`
	Name        string `json:"name,omitempty"`
	PublicInfo  any    `json:"public_info,omitempty"`
	Defacs      string `json:"defacs,omitempty"`
	OwnerUserID string `json:"owner_user_id,omitempty"`
}

type tinodeTopicsPatchRequest struct {
	Items []tinodeTopicPatchItem `json:"items,omitempty"`
}

type tinodeTopicsPatchResponse struct {
	OK         bool     `json:"ok"`
	Updated    []string `json:"updated,omitempty"`
	Direct     []string `json:"direct,omitempty"`
	Unresolved []string `json:"unresolved,omitempty"`
}

type tinodeMemberUpsertRequest struct {
	PBCollection string `json:"pb_collection,omitempty"`
	PBRecordID   string `json:"pb_record_id,omitempty"`

	// Optional direct Tinode user identifiers.
	// Either provide pb_* fields or any tinode_* field.
	TinodeUserID string `json:"tinode_user_id,omitempty"` // e.g. "usr2il9suCbuko" or "2il9suCbuko"

	// Tinode access mode to set as "given" for the member (e.g. "JRWP", "JR", "N").
	// Empty string means "use topic default" when inviting a new user.
	Mode string `json:"mode,omitempty"`
}

type tinodeMemberBatchItem struct {
	PBCollection string `json:"pb_collection,omitempty"`
	PBRecordID   string `json:"pb_record_id,omitempty"`
	TinodeUserID string `json:"tinode_user_id,omitempty"`
	Role         string `json:"role,omitempty"`
	Mode         string `json:"mode,omitempty"`
	Remove       bool   `json:"remove,omitempty"`
}

type tinodeMemberBatchRequest struct {
	Items []tinodeMemberBatchItem `json:"items,omitempty"`
}

type tinodeMemberSyncRequest struct {
	Items        []tinodeMemberBatchItem `json:"items,omitempty"`
	PruneMissing bool                    `json:"prune_missing,omitempty"`
}

type tinodeMemberOpResponse struct {
	OK bool `json:"ok"`
}

type tinodeMemberBatchResponse struct {
	OK         bool     `json:"ok"`
	Upserted   []string `json:"upserted,omitempty"`
	Removed    []string `json:"removed,omitempty"`
	Direct     []string `json:"direct,omitempty"`
	Unresolved []string `json:"unresolved,omitempty"`
}

type tinodeUsersStateRequest struct {
	DesiredState  string   `json:"desired_state,omitempty"`
	UserIDs       []string `json:"user_ids,omitempty"`
	TinodeUserIDs []string `json:"tinode_user_ids,omitempty"`
	Notes         string   `json:"notes,omitempty"`
}

type tinodeUsersStateResponse struct {
	OK         bool     `json:"ok"`
	Updated    []string `json:"updated,omitempty"`
	Direct     []string `json:"direct,omitempty"`
	Unresolved []string `json:"unresolved,omitempty"`
}

type tinodeUsersKickRequest struct {
	UserIDs       []string `json:"user_ids,omitempty"`
	TinodeUserIDs []string `json:"tinode_user_ids,omitempty"`
}

type tinodeUsersKickResponse struct {
	OK         bool     `json:"ok"`
	Kicked     []string `json:"kicked,omitempty"`
	Unresolved []string `json:"unresolved,omitempty"`
}

type tinodeTopicsDeleteRequest struct {
	TopicRefs []string `json:"topic_refs,omitempty"`
}

type tinodeTopicsDeleteResponse struct {
	OK         bool     `json:"ok"`
	Deleted    []string `json:"deleted,omitempty"`
	Direct     []string `json:"direct,omitempty"`
	Unresolved []string `json:"unresolved,omitempty"`
}

type tinodeMembersListResponse struct {
	Topic string           `json:"topic"`
	Subs  []map[string]any `json:"subs"`
}

func isTinodeAttachOK(ctrl *tinodeCtrl) bool {
	if ctrl == nil {
		return false
	}
	return ctrl.Code == http.StatusOK || ctrl.Code == http.StatusNotModified
}

func registerTinodeACLRoutes(r *router.Router[*core.RequestEvent]) {
	// Control-plane endpoints: require PocketBase superuser auth.
	group := r.Group("/api/tinode").Bind(apis.RequireSuperuserAuth())

	group.POST("/topics", handleTinodeCreateTopic)
	group.POST("/topics/delete", handleTinodeDeleteTopics)
	group.POST("/topics/patch", handleTinodePatchTopics)
	group.GET("/topics/{topic}/members", handleTinodeListMembers)
	group.PUT("/topics/{topic}/members", handleTinodeUpsertMember)
	group.DELETE("/topics/{topic}/members", handleTinodeRemoveMember)
	group.POST("/topics/{topic}/members/batch", handleTinodeBatchMembers)
	group.POST("/topics/{topic}/members/sync", handleTinodeSyncMembers)
	group.POST("/users/state", handleTinodeUsersState)
	group.POST("/users/kick", handleTinodeUsersKick)
}

func handleTinodeCreateTopic(e *core.RequestEvent) error {
	var req tinodeCreateTopicRequest
	if err := e.BindBody(&req); err != nil {
		return e.BadRequestError("Malformed JSON body.", err)
	}

	tinodeTopic := "new"
	switch strings.ToLower(strings.TrimSpace(req.Kind)) {
	case "", "grp", "group":
		tinodeTopic = "new"
	case "chn", "channel":
		tinodeTopic = "nch"
	default:
		return e.BadRequestError("Invalid kind (expected grp|chn).", nil)
	}

	ctx, cancel := context.WithTimeout(e.Request.Context(), 30*time.Second)
	defer cancel()

	client, err := tinodeLoginAsService(ctx, e.App)
	if err != nil {
		return e.InternalServerError("Tinode admin login failed.", err)
	}
	defer client.Release()

	set := map[string]any{}
	desc := map[string]any{}
	if req.Public != nil {
		desc["public"] = req.Public
	}
	if req.Defacs != nil {
		desc["defacs"] = map[string]any{
			"auth": strings.TrimSpace(req.Defacs.Auth),
			"anon": strings.TrimSpace(req.Defacs.Anon),
		}
	}
	if len(desc) > 0 {
		set["desc"] = desc
	}
	if len(req.Tags) > 0 {
		set["tags"] = req.Tags
	}

	ctrl, err := client.sub(ctx, tinodeTopic, set)
	if err != nil {
		return e.InternalServerError("Tinode topic creation failed.", err)
	}
	if ctrl == nil || ctrl.Code != http.StatusOK {
		return e.InternalServerError("Tinode topic creation failed.", fmt.Errorf("tinode ctrl: code=%d text=%q", ctrl.Code, ctrl.Text))
	}
	if strings.TrimSpace(ctrl.Topic) == "" {
		return e.InternalServerError("Tinode topic creation failed.", errors.New("missing ctrl.topic"))
	}

	return e.JSON(http.StatusOK, tinodeCreateTopicResponse{Topic: ctrl.Topic})
}

func handleTinodeDeleteTopics(e *core.RequestEvent) error {
	var req tinodeTopicsDeleteRequest
	if err := e.BindBody(&req); err != nil {
		return e.BadRequestError("Malformed JSON body.", err)
	}
	if len(req.TopicRefs) == 0 {
		return e.BadRequestError("Topic refs are required.", nil)
	}

	ctx, cancel := context.WithTimeout(e.Request.Context(), 60*time.Second)
	defer cancel()

	var deleted []string
	var direct []string
	var unresolved []string

	for _, ref := range req.TopicRefs {
		ref = strings.TrimSpace(ref)
		if ref == "" {
			continue
		}

		topicRecord, topicID, err := resolveTinodeTopicRef(ctx, e.App, ref)
		if err != nil {
			unresolved = append(unresolved, ref)
			continue
		}

		if topicRecord != nil {
			if err := e.App.DeleteWithContext(ctx, topicRecord); err != nil {
				unresolved = append(unresolved, ref)
				e.App.Logger().Warn("tinode: batch topic delete failed", "topic", ref, "err", err)
				continue
			}
			deleted = append(deleted, topicRecord.Id)
			continue
		}

		if err := tryDeleteTinodeTopic(ctx, e.App, topicID); err != nil {
			unresolved = append(unresolved, ref)
			e.App.Logger().Warn("tinode: direct topic delete failed", "topic", ref, "err", err)
			continue
		}
		direct = append(direct, topicID)
	}

	if len(deleted) == 0 && len(direct) == 0 && len(unresolved) > 0 {
		return e.InternalServerError("Failed to delete requested topics.", errors.New("no topics deleted"))
	}

	return e.JSON(http.StatusOK, tinodeTopicsDeleteResponse{
		OK:         len(unresolved) == 0,
		Deleted:    deleted,
		Direct:     direct,
		Unresolved: unresolved,
	})
}

func handleTinodePatchTopics(e *core.RequestEvent) error {
	var req tinodeTopicsPatchRequest
	if err := e.BindBody(&req); err != nil {
		return e.BadRequestError("Malformed JSON body.", err)
	}
	if len(req.Items) == 0 {
		return e.BadRequestError("Patch items are required.", nil)
	}

	ctx, cancel := context.WithTimeout(e.Request.Context(), 60*time.Second)
	defer cancel()

	var updated []string
	var direct []string
	var unresolved []string

	for _, item := range req.Items {
		topicRecord, topicID, err := resolveTinodeTopicRef(ctx, e.App, item.TopicRef)
		if err != nil {
			unresolved = append(unresolved, item.TopicRef)
			continue
		}

		if topicRecord != nil {
			if err := applyTinodeTopicPatchToRecord(ctx, e.App, topicRecord, item); err != nil {
				unresolved = append(unresolved, item.TopicRef)
				e.App.Logger().Warn("tinode: topic patch failed", "topic", item.TopicRef, "err", err)
				continue
			}
			updated = append(updated, topicRecord.Id)
			continue
		}

		if err := applyDirectTinodeTopicPatch(ctx, e.App, topicID, item); err != nil {
			unresolved = append(unresolved, item.TopicRef)
			e.App.Logger().Warn("tinode: direct topic patch failed", "topic", item.TopicRef, "err", err)
			continue
		}
		direct = append(direct, topicID)
	}

	if len(updated) == 0 && len(direct) == 0 && len(unresolved) > 0 {
		return e.InternalServerError("Failed to patch requested topics.", errors.New("no topics updated"))
	}

	return e.JSON(http.StatusOK, tinodeTopicsPatchResponse{
		OK:         len(unresolved) == 0,
		Updated:    updated,
		Direct:     direct,
		Unresolved: unresolved,
	})
}

func handleTinodeListMembers(e *core.RequestEvent) error {
	topic := strings.TrimSpace(e.Request.PathValue("topic"))
	if topic == "" {
		return e.BadRequestError("Missing topic.", nil)
	}

	limit := 1024
	if raw := strings.TrimSpace(e.Request.URL.Query().Get("limit")); raw != "" {
		if parsed, err := strconv.Atoi(raw); err == nil && parsed > 0 && parsed <= 10000 {
			limit = parsed
		} else {
			return e.BadRequestError("Invalid limit (expected 1..10000).", nil)
		}
	}

	ctx, cancel := context.WithTimeout(e.Request.Context(), 30*time.Second)
	defer cancel()

	client, err := tinodeLoginAsService(ctx, e.App)
	if err != nil {
		return e.InternalServerError("Tinode admin login failed.", err)
	}
	defer client.Release()

	// Ensure the service user is attached; otherwise Tinode may only return own sub.
	if ctrl, err := client.sub(ctx, topic, nil); err != nil {
		return e.InternalServerError("Tinode attach failed.", err)
	} else if !isTinodeAttachOK(ctrl) {
		return e.InternalServerError("Tinode attach failed.", fmt.Errorf("tinode ctrl: code=%d text=%q", ctrl.Code, ctrl.Text))
	}

	subs, err := client.getSubs(ctx, topic, limit)
	if err != nil {
		return e.InternalServerError("Tinode get.sub failed.", err)
	}

	return e.JSON(http.StatusOK, tinodeMembersListResponse{Topic: topic, Subs: subs})
}

func handleTinodeUpsertMember(e *core.RequestEvent) error {
	topic := strings.TrimSpace(e.Request.PathValue("topic"))
	if topic == "" {
		return e.BadRequestError("Missing topic.", nil)
	}

	ctx, cancel := context.WithTimeout(e.Request.Context(), 30*time.Second)
	defer cancel()

	var req tinodeMemberUpsertRequest
	if err := e.BindBody(&req); err != nil {
		return e.BadRequestError("Malformed JSON body.", err)
	}

	targetUserID, err := resolveTinodeTargetUserID(ctx, e.App, req)
	if err != nil {
		return e.BadRequestError("Invalid member selector.", err)
	}

	client, err := tinodeLoginAsService(ctx, e.App)
	if err != nil {
		return e.InternalServerError("Tinode admin login failed.", err)
	}
	defer client.Release()

	// Ensure the service user is attached to the topic before doing ACL operations.
	if ctrl, err := client.sub(ctx, topic, nil); err != nil {
		return e.InternalServerError("Tinode attach failed.", err)
	} else if !isTinodeAttachOK(ctrl) {
		return e.InternalServerError("Tinode attach failed.", fmt.Errorf("tinode ctrl: code=%d text=%q", ctrl.Code, ctrl.Text))
	}

	if ctrl, err := client.setSubGiven(ctx, topic, targetUserID, strings.TrimSpace(req.Mode)); err != nil {
		return e.InternalServerError("Tinode ACL update failed.", err)
	} else if ctrl == nil || ctrl.Code != http.StatusOK {
		return e.InternalServerError("Tinode ACL update failed.", fmt.Errorf("tinode ctrl: code=%d text=%q", ctrl.Code, ctrl.Text))
	}

	return e.JSON(http.StatusOK, tinodeMemberOpResponse{OK: true})
}

func handleTinodeRemoveMember(e *core.RequestEvent) error {
	topic := strings.TrimSpace(e.Request.PathValue("topic"))
	if topic == "" {
		return e.BadRequestError("Missing topic.", nil)
	}

	ctx, cancel := context.WithTimeout(e.Request.Context(), 30*time.Second)
	defer cancel()

	var req tinodeMemberUpsertRequest
	if err := e.BindBody(&req); err != nil {
		return e.BadRequestError("Malformed JSON body.", err)
	}

	targetUserID, err := resolveTinodeTargetUserID(ctx, e.App, req)
	if err != nil {
		return e.BadRequestError("Invalid member selector.", err)
	}

	client, err := tinodeLoginAsService(ctx, e.App)
	if err != nil {
		return e.InternalServerError("Tinode admin login failed.", err)
	}
	defer client.Release()

	if ctrl, err := client.sub(ctx, topic, nil); err != nil {
		return e.InternalServerError("Tinode attach failed.", err)
	} else if !isTinodeAttachOK(ctrl) {
		return e.InternalServerError("Tinode attach failed.", fmt.Errorf("tinode ctrl: code=%d text=%q", ctrl.Code, ctrl.Text))
	}

	if ctrl, err := client.delSub(ctx, topic, targetUserID); err != nil {
		return e.InternalServerError("Tinode member remove failed.", err)
	} else if ctrl == nil || ctrl.Code != http.StatusOK {
		return e.InternalServerError("Tinode member remove failed.", fmt.Errorf("tinode ctrl: code=%d text=%q", ctrl.Code, ctrl.Text))
	}

	return e.JSON(http.StatusOK, tinodeMemberOpResponse{OK: true})
}

func handleTinodeBatchMembers(e *core.RequestEvent) error {
	topicRef := strings.TrimSpace(e.Request.PathValue("topic"))
	if topicRef == "" {
		return e.BadRequestError("Missing topic.", nil)
	}

	var req tinodeMemberBatchRequest
	if err := e.BindBody(&req); err != nil {
		return e.BadRequestError("Malformed JSON body.", err)
	}
	if len(req.Items) == 0 {
		return e.BadRequestError("Batch items are required.", nil)
	}

	ctx, cancel := context.WithTimeout(e.Request.Context(), 60*time.Second)
	defer cancel()

	topicRecord, topicID, err := resolveTinodeTopicRef(ctx, e.App, topicRef)
	if err != nil {
		return e.BadRequestError("Invalid topic.", err)
	}

	var upserted []string
	var removed []string
	var direct []string
	var unresolved []string

	for _, item := range req.Items {
		if item.Remove {
			recordID, directTarget, err := removeTinodeMemberByBatchItem(ctx, e.App, topicRecord, topicID, item)
			if err != nil {
				unresolved = append(unresolved, batchItemIdentity(item))
				e.App.Logger().Warn("tinode: batch remove member failed", "topic", topicID, "item", batchItemIdentity(item), "err", err)
				continue
			}
			if recordID != "" {
				removed = append(removed, recordID)
			}
			if directTarget != "" {
				direct = append(direct, directTarget)
			}
			continue
		}

		recordID, directTarget, err := upsertTinodeMemberByBatchItem(ctx, e.App, topicRecord, topicID, item)
		if err != nil {
			unresolved = append(unresolved, batchItemIdentity(item))
			e.App.Logger().Warn("tinode: batch upsert member failed", "topic", topicID, "item", batchItemIdentity(item), "err", err)
			continue
		}
		if recordID != "" {
			upserted = append(upserted, recordID)
		}
		if directTarget != "" {
			direct = append(direct, directTarget)
		}
	}

	if len(upserted) == 0 && len(removed) == 0 && len(direct) == 0 && len(unresolved) > 0 {
		return e.InternalServerError("Failed to process member batch.", errors.New("no batch items succeeded"))
	}

	return e.JSON(http.StatusOK, tinodeMemberBatchResponse{
		OK:         len(unresolved) == 0,
		Upserted:   upserted,
		Removed:    removed,
		Direct:     direct,
		Unresolved: unresolved,
	})
}

func handleTinodeSyncMembers(e *core.RequestEvent) error {
	topicRef := strings.TrimSpace(e.Request.PathValue("topic"))
	if topicRef == "" {
		return e.BadRequestError("Missing topic.", nil)
	}

	var req tinodeMemberSyncRequest
	if err := e.BindBody(&req); err != nil {
		return e.BadRequestError("Malformed JSON body.", err)
	}

	ctx, cancel := context.WithTimeout(e.Request.Context(), 90*time.Second)
	defer cancel()

	topicRecord, topicID, err := resolveTinodeTopicRef(ctx, e.App, topicRef)
	if err != nil {
		return e.BadRequestError("Invalid topic.", err)
	}
	if topicRecord == nil {
		return e.BadRequestError("Member sync requires a managed tinode_topics record.", nil)
	}

	desiredPBUsers := make(map[string]tinodeMemberBatchItem)
	var ownerUsers []string
	var upserted []string
	var removed []string
	var unresolved []string

	for _, item := range req.Items {
		pbUserID, _, err := resolveTinodeMemberBatchUser(ctx, e.App, item)
		if err != nil || pbUserID == "" {
			unresolved = append(unresolved, batchItemIdentity(item))
			continue
		}
		desiredPBUsers[pbUserID] = item
		if strings.EqualFold(strings.TrimSpace(item.Role), "owner") {
			ownerUsers = append(ownerUsers, pbUserID)
		}
	}

	if len(ownerUsers) > 1 {
		return e.BadRequestError("Member sync supports at most one owner.", nil)
	}
	if len(ownerUsers) == 1 && strings.TrimSpace(topicRecord.GetString("owner")) != ownerUsers[0] {
		topicRecord.Set("owner", ownerUsers[0])
		if err := e.App.SaveWithContext(ctx, topicRecord); err != nil {
			return e.InternalServerError("Failed to sync topic owner.", err)
		}
	}

	for _, item := range desiredPBUsers {
		recordID, _, err := upsertTinodeMemberByBatchItem(ctx, e.App, topicRecord, topicID, item)
		if err != nil {
			unresolved = append(unresolved, batchItemIdentity(item))
			e.App.Logger().Warn("tinode: member sync upsert failed", "topic", topicID, "item", batchItemIdentity(item), "err", err)
			continue
		}
		if recordID != "" {
			upserted = append(upserted, recordID)
		}
	}

	if req.PruneMissing {
		current, err := e.App.FindAllRecords(
			tinodeMembersCollection,
			dbx.HashExp{"topic": topicRecord.Id},
		)
		if err != nil {
			return e.InternalServerError("Failed to load current topic members.", err)
		}

		for _, member := range current {
			if member == nil {
				continue
			}
			userID := strings.TrimSpace(member.GetString("user"))
			if _, keep := desiredPBUsers[userID]; keep {
				continue
			}
			if err := e.App.DeleteWithContext(ctx, member); err != nil {
				unresolved = append(unresolved, member.Id)
				e.App.Logger().Warn("tinode: member sync prune failed", "topic", topicID, "member", member.Id, "err", err)
				continue
			}
			removed = append(removed, member.Id)
		}
	}

	if len(upserted) == 0 && len(removed) == 0 && len(unresolved) > 0 {
		return e.InternalServerError("Failed to sync topic members.", errors.New("no member sync operations succeeded"))
	}

	return e.JSON(http.StatusOK, tinodeMemberBatchResponse{
		OK:         len(unresolved) == 0,
		Upserted:   upserted,
		Removed:    removed,
		Unresolved: unresolved,
	})
}

func handleTinodeUsersState(e *core.RequestEvent) error {
	var req tinodeUsersStateRequest
	if err := e.BindBody(&req); err != nil {
		return e.BadRequestError("Malformed JSON body.", err)
	}

	state := normalizeTinodeDesiredState(req.DesiredState)
	if state == "" {
		return e.BadRequestError("Invalid desired_state (expected ok|susp).", nil)
	}

	ctx, cancel := context.WithTimeout(e.Request.Context(), 60*time.Second)
	defer cancel()

	var updated []string
	var direct []string
	var unresolved []string

	for _, userRecordID := range req.UserIDs {
		userRecordID = strings.TrimSpace(userRecordID)
		if userRecordID == "" {
			continue
		}
		controlID, err := upsertTinodeUserControlByPBUser(ctx, e.App, userRecordID, state, req.Notes)
		if err != nil {
			unresolved = append(unresolved, userRecordID)
			e.App.Logger().Warn("tinode: failed batch user state upsert by user id", "user", userRecordID, "err", err)
			continue
		}
		updated = append(updated, controlID)
	}

	for _, tinodeUserID := range req.TinodeUserIDs {
		tinodeUserID = strings.TrimSpace(tinodeUserID)
		if tinodeUserID == "" {
			continue
		}
		controlID, appliedDirect, err := upsertTinodeUserControlByTinodeUserID(ctx, e.App, tinodeUserID, state, req.Notes)
		if err != nil {
			unresolved = append(unresolved, tinodeUserID)
			e.App.Logger().Warn("tinode: failed batch user state by tinode user id", "tinode_user_id", tinodeUserID, "err", err)
			continue
		}
		if appliedDirect {
			direct = append(direct, tinodeUserID)
		}
		if controlID != "" {
			updated = append(updated, controlID)
		}
	}

	if len(updated) == 0 && len(direct) == 0 && len(unresolved) > 0 {
		return e.InternalServerError("Failed to update requested users state.", errors.New("no targets updated"))
	}

	return e.JSON(http.StatusOK, tinodeUsersStateResponse{
		OK:         len(unresolved) == 0,
		Updated:    updated,
		Direct:     direct,
		Unresolved: unresolved,
	})
}

func handleTinodeUsersKick(e *core.RequestEvent) error {
	var req tinodeUsersKickRequest
	if err := e.BindBody(&req); err != nil {
		return e.BadRequestError("Malformed JSON body.", err)
	}
	if len(req.UserIDs) == 0 && len(req.TinodeUserIDs) == 0 {
		return e.BadRequestError("At least one user identifier is required.", nil)
	}

	ctx, cancel := context.WithTimeout(e.Request.Context(), 60*time.Second)
	defer cancel()

	var kicked []string
	var unresolved []string

	for _, userRecordID := range req.UserIDs {
		userRecordID = strings.TrimSpace(userRecordID)
		if userRecordID == "" {
			continue
		}
		if err := kickTinodePBUser(ctx, e.App, userRecordID); err != nil {
			unresolved = append(unresolved, userRecordID)
			e.App.Logger().Warn("tinode: failed to kick pb user", "user", userRecordID, "err", err)
			continue
		}
		kicked = append(kicked, userRecordID)
	}

	for _, tinodeUserID := range req.TinodeUserIDs {
		tinodeUserID = strings.TrimSpace(tinodeUserID)
		if tinodeUserID == "" {
			continue
		}
		if err := kickTinodeUserID(ctx, e.App, tinodeUserID); err != nil {
			unresolved = append(unresolved, tinodeUserID)
			e.App.Logger().Warn("tinode: failed to kick tinode user", "tinode_user_id", tinodeUserID, "err", err)
			continue
		}
		kicked = append(kicked, tinodeUserID)
	}

	if len(kicked) == 0 && len(unresolved) > 0 {
		return e.InternalServerError("Failed to kick requested users.", errors.New("no users kicked"))
	}

	return e.JSON(http.StatusOK, tinodeUsersKickResponse{
		OK:         len(unresolved) == 0,
		Kicked:     kicked,
		Unresolved: unresolved,
	})
}

func resolveTinodeTargetUserID(ctx context.Context, app core.App, req tinodeMemberUpsertRequest) (string, error) {
	if u := strings.TrimSpace(req.TinodeUserID); u != "" {
		return normalizeTinodeUserID(u)
	}

	collection := strings.TrimSpace(req.PBCollection)
	if collection == "" {
		collection = strings.TrimSpace(os.Getenv(envTinodeDefaultAuthCollection))
		if collection == "" {
			collection = "users"
		}
	}
	recordID := strings.TrimSpace(req.PBRecordID)
	if recordID == "" {
		return "", errors.New("missing pb_record_id or tinode_user_id")
	}

	authRecord, err := app.FindRecordById(collection, recordID)
	if err != nil {
		return "", fmt.Errorf("pocketbase auth record not found: %w", err)
	}

	userID, err := ensureTinodeUserIDForAuthRecord(ctx, app, authRecord)
	if err != nil {
		return "", err
	}
	return userID, nil
}

func normalizeTinodeUserID(value string) (string, error) {
	value = strings.TrimSpace(value)
	if value == "" {
		return "", errors.New("empty tinode user id")
	}
	if strings.HasPrefix(value, "usr") {
		uid := strings.TrimPrefix(value, "usr")
		if err := validateTinodeUID(uid); err != nil {
			return "", err
		}
		return "usr" + uid, nil
	}
	// Assume it's a raw UID.
	if err := validateTinodeUID(value); err != nil {
		return "", err
	}
	return "usr" + value, nil
}

func batchItemIdentity(item tinodeMemberBatchItem) string {
	if v := strings.TrimSpace(item.PBRecordID); v != "" {
		return v
	}
	if v := strings.TrimSpace(item.TinodeUserID); v != "" {
		return v
	}
	return "<unknown>"
}

func tinodeLoginAsService(ctx context.Context, app core.App) (*tinodeServiceClient, error) {
	client, err := globalTinodeServicePool.acquire(ctx, app)
	if err != nil {
		return nil, err
	}
	return &tinodeServiceClient{client: client, pool: globalTinodeServicePool}, nil
}

func defaultTinodeGrpcAddr() string {
	if v := strings.TrimSpace(os.Getenv(envTinodeGrpcAddr)); v != "" {
		return v
	}
	if raw := strings.TrimSpace(os.Getenv(envTinodePublicURL)); raw != "" {
		if u, err := url.Parse(raw); err == nil {
			host := strings.TrimSpace(u.Hostname())
			if host != "" {
				return host + ":16060"
			}
		}
	}
	return "127.0.0.1:16060"
}

func newAuthenticatedTinodeClientWithCtrl(ctx context.Context, pbJWT string, userAgent string) (tinodeClient, *tinodeCtrl, error) {
	pbJWT = strings.TrimSpace(pbJWT)
	if pbJWT == "" {
		return nil, nil, errors.New("missing pb jwt")
	}
	if strings.TrimSpace(userAgent) == "" {
		userAgent = "pb-tinode"
	}

	transport := strings.ToLower(strings.TrimSpace(os.Getenv("TINODE_TRANSPORT")))
	grpcOnly := transport == "grpc"
	lpOnly := transport == "lp" || transport == "longpoll"

	// Prefer gRPC MessageLoop for internal control-plane robustness unless explicitly disabled.
	if !lpOnly {
		grpcAddr := defaultTinodeGrpcAddr()
		if grpcAddr != "" {
			if grpcClient, err := newTinodeGRPCClient(ctx, grpcAddr); err == nil {
				if ctrl, err := grpcClient.hi(ctx, userAgent); err != nil || ctrl == nil || (ctrl.Code != http.StatusOK && ctrl.Code != http.StatusCreated) {
					_ = grpcClient.Close()
				} else if loginCtrl, err := grpcClient.login(ctx, "pb", []byte(pbJWT)); err != nil || loginCtrl == nil || loginCtrl.Code != http.StatusOK {
					_ = grpcClient.Close()
				} else {
					return grpcClient, loginCtrl, nil
				}
			} else if grpcOnly {
				return nil, nil, err
			}
		} else if grpcOnly {
			return nil, nil, errors.New("TINODE_GRPC_ADDR is required when TINODE_TRANSPORT=grpc")
		}
	}

	// Fallback: legacy longpoll transport.
	if grpcOnly {
		return nil, nil, errors.New("tinode grpc transport required but grpc login failed")
	}
	tinodePublicURL := strings.TrimSpace(os.Getenv(envTinodePublicURL))
	if tinodePublicURL == "" {
		tinodePublicURL = defaultTinodePublicURL
	}
	apiKey := strings.TrimSpace(os.Getenv(envTinodeAPIKey))
	if apiKey == "" {
		apiKey = defaultTinodeAPIKey
	}

	lp, err := newTinodeLPClient(tinodePublicURL, apiKey)
	if err != nil {
		return nil, nil, err
	}
	if err := lp.open(ctx); err != nil {
		return nil, nil, err
	}
	if ctrl, err := lp.hi(ctx, userAgent); err != nil {
		return nil, nil, err
	} else if ctrl == nil || ctrl.Code != http.StatusOK {
		return nil, nil, fmt.Errorf("tinode hi failed: code=%d text=%q", ctrl.Code, ctrl.Text)
	}
	loginCtrl, err := lp.login(ctx, "pb", []byte(pbJWT))
	if err != nil {
		return nil, nil, err
	}
	if loginCtrl == nil || loginCtrl.Code != http.StatusOK {
		return nil, nil, fmt.Errorf("tinode login failed: code=%d text=%q", loginCtrl.Code, loginCtrl.Text)
	}

	return lp, loginCtrl, nil
}

func newAuthenticatedTinodeClient(ctx context.Context, pbJWT string, userAgent string) (tinodeClient, error) {
	client, _, err := newAuthenticatedTinodeClientWithCtrl(ctx, pbJWT, userAgent)
	return client, err
}

func newAuthenticatedTinodeServiceClient(ctx context.Context, app core.App) (tinodeClient, error) {
	// Ensure a dedicated PB auth record exists for Tinode control-plane actions.
	serviceRec, err := getOrCreateTinodeServiceRecord(app)
	if err != nil {
		return nil, err
	}

	pbJWT, err := serviceRec.NewAuthToken()
	if err != nil {
		return nil, fmt.Errorf("failed to mint service PB auth token: %w", err)
	}
	return newAuthenticatedTinodeClient(ctx, pbJWT, "pb-tinode-acl")
}

func getOrCreateTinodeServiceRecord(app core.App) (*core.Record, error) {
	collection := strings.TrimSpace(os.Getenv(envTinodeServiceAuthCollection))
	if collection == "" {
		collection = "users"
	}
	collectionModel, err := app.FindCollectionByNameOrId(collection)
	if err != nil {
		return nil, fmt.Errorf("failed to load service auth collection %q: %w", collection, err)
	}
	if !collectionModel.IsAuth() {
		return nil, fmt.Errorf("%q is not an auth collection", collectionModel.Name)
	}

	if rid := strings.TrimSpace(os.Getenv(envTinodeServiceRecordID)); rid != "" {
		record, err := app.FindRecordById(collectionModel, rid)
		if err != nil {
			return nil, fmt.Errorf("failed to load service record %q: %w", rid, err)
		}
		return record, nil
	}

	email := strings.TrimSpace(os.Getenv(envTinodeServiceEmail))
	if email == "" {
		email = "tinode-admin@local.test"
	}

	record, err := app.FindAuthRecordByEmail(collectionModel, email)
	if err == nil && record != nil {
		return record, nil
	}

	// Auto-create it (superuser-only routes are the only ones allowed to trigger this).
	record = core.NewRecord(collectionModel)
	record.SetEmail(email)
	record.SetRandomPassword()
	record.SetVerified(true)

	if err := app.Save(record); err != nil {
		return nil, fmt.Errorf("failed to create service record: %w", err)
	}
	return record, nil
}

func getTinodeServiceAuthLevel() string {
	level := strings.ToLower(strings.TrimSpace(os.Getenv(envTinodeServiceAuthLevel)))
	switch level {
	case "", "root":
		return "root"
	case "auth":
		return "auth"
	default:
		return "root"
	}
}

func isTinodeServiceRecord(record *core.Record) bool {
	if record == nil {
		return false
	}

	serviceCollection := strings.TrimSpace(os.Getenv(envTinodeServiceAuthCollection))
	if serviceCollection == "" {
		serviceCollection = "users"
	}
	if !strings.EqualFold(record.Collection().Name, serviceCollection) && record.Collection().Id != serviceCollection {
		return false
	}

	if serviceRecordID := strings.TrimSpace(os.Getenv(envTinodeServiceRecordID)); serviceRecordID != "" {
		return record.Id == serviceRecordID
	}

	serviceEmail := strings.TrimSpace(os.Getenv(envTinodeServiceEmail))
	if serviceEmail == "" {
		serviceEmail = "tinode-admin@local.test"
	}
	return strings.EqualFold(strings.TrimSpace(record.Email()), serviceEmail)
}

func ensureTinodeUserIDForAuthRecord(ctx context.Context, app core.App, authRecord *core.Record) (string, error) {
	if authRecord == nil {
		return "", errors.New("missing pocketbase auth record")
	}
	if !authRecord.Collection().IsAuth() {
		return "", fmt.Errorf("%q is not an auth collection record", authRecord.Collection().Name)
	}

	uid, err := findTinodeUID(app, authRecord.Collection().Id, authRecord.Id)
	if err != nil {
		return "", err
	}
	if uid != "" {
		return formatTinodeUserID(uid), nil
	}

	// No link yet: pre-provision by logging into Tinode using a freshly minted PB auth token.
	token, err := authRecord.NewAuthToken()
	if err != nil {
		return "", fmt.Errorf("failed to mint PB auth token: %w", err)
	}

	client, loginCtrl, err := newAuthenticatedTinodeClientWithCtrl(ctx, token, "pb-tinode-provision")
	if err != nil {
		return "", err
	}
	defer client.Close()

	// The link is expected to be created via Tinode->PB /_tinode/link callback.
	uid, err = findTinodeUID(app, authRecord.Collection().Id, authRecord.Id)
	if err == nil && uid != "" {
		return formatTinodeUserID(uid), nil
	}

	// Fallback: derive from ctrl.params.user.
	if loginCtrl != nil && loginCtrl.Params != nil {
		if user, _ := loginCtrl.Params["user"].(string); strings.HasPrefix(user, "usr") {
			uid2 := strings.TrimPrefix(user, "usr")
			if err := validateTinodeUID(uid2); err == nil {
				_ = upsertTinodeLinkRecord(app, authRecord, uid2)
				return "usr" + uid2, nil
			}
		}
	}

	if err != nil {
		return "", err
	}
	return "", errors.New("tinode uid still missing after provisioning")
}

func findExistingTinodeUserIDForAuthRecord(app core.App, authRecord *core.Record) (string, error) {
	if authRecord == nil {
		return "", errors.New("missing pocketbase auth record")
	}
	uid, err := findTinodeUID(app, authRecord.Collection().Id, authRecord.Id)
	if err != nil {
		return "", err
	}
	if uid == "" {
		return "", nil
	}
	return formatTinodeUserID(uid), nil
}

func getDesiredTinodeUserState(app core.App, userRecordID string) string {
	userRecordID = strings.TrimSpace(userRecordID)
	if userRecordID == "" || app == nil {
		return ""
	}

	record, err := app.FindFirstRecordByFilter(
		tinodeUserControlsCollection,
		"user = {:user}",
		dbx.Params{"user": userRecordID},
	)
	if err != nil || record == nil {
		return ""
	}
	return normalizeTinodeDesiredState(record.GetString("desired_state"))
}

func upsertTinodeUserControlByPBUser(ctx context.Context, app core.App, userRecordID, desiredState, notes string) (string, error) {
	userRecordID = strings.TrimSpace(userRecordID)
	if userRecordID == "" {
		return "", errors.New("missing user record id")
	}

	collection, err := app.FindCollectionByNameOrId(tinodeUserControlsCollection)
	if err != nil {
		return "", err
	}

	record, err := app.FindFirstRecordByFilter(
		collection,
		"user = {:user}",
		dbx.Params{"user": userRecordID},
	)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return "", err
	}
	if record == nil || errors.Is(err, sql.ErrNoRows) {
		record = core.NewRecord(collection)
		record.Set("user", userRecordID)
	}

	record.Set("desired_state", desiredState)
	if strings.TrimSpace(notes) != "" {
		record.Set("notes", notes)
	}

	if err := app.SaveWithContext(ctx, record); err != nil {
		return "", err
	}
	return record.Id, nil
}

func upsertTinodeUserControlByTinodeUserID(ctx context.Context, app core.App, tinodeUserID, desiredState, notes string) (controlID string, appliedDirect bool, err error) {
	tinodeUserID, err = normalizeTinodeUserID(tinodeUserID)
	if err != nil {
		return "", false, err
	}

	link, err := app.FindFirstRecordByFilter(
		tinodeLinksCollection,
		"tinode_user_id = {:uid}",
		dbx.Params{"uid": tinodeUserID},
	)
	if err == nil && link != nil {
		userRecordID := strings.TrimSpace(link.GetString("pb_record_id"))
		if userRecordID != "" {
			controlID, err = upsertTinodeUserControlByPBUser(ctx, app, userRecordID, desiredState, notes)
			return controlID, false, err
		}
	}
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return "", false, err
	}

	// No PB mapping found: apply one-shot direct control.
	if err := applyTinodeUserState(ctx, app, tinodeUserID, desiredState); err != nil {
		return "", false, err
	}
	return "", true, nil
}

func kickTinodePBUser(ctx context.Context, app core.App, userRecordID string) error {
	userRecord, err := resolvePBUserRecord(ctx, app, userRecordID)
	if err != nil {
		return err
	}

	tinodeUserID, err := findExistingTinodeUserIDForAuthRecord(app, userRecord)
	if err != nil {
		return err
	}
	if tinodeUserID == "" {
		return nil
	}

	control, err := findTinodeUserControlByPBUser(ctx, app, userRecordID)
	if err != nil {
		return err
	}
	if control != nil && normalizeTinodeDesiredState(control.GetString("desired_state")) == "susp" {
		return applyTinodeUserState(ctx, app, tinodeUserID, "susp")
	}

	return kickTinodeUserByStateToggle(ctx, app, tinodeUserID)
}

func kickTinodeUserID(ctx context.Context, app core.App, tinodeUserID string) error {
	normalized, err := normalizeTinodeUserID(tinodeUserID)
	if err != nil {
		return err
	}

	link, err := app.FindFirstRecordByFilter(
		tinodeLinksCollection,
		"tinode_user_id = {:uid}",
		dbx.Params{"uid": normalized},
	)
	if err == nil && link != nil {
		if userRecordID := strings.TrimSpace(link.GetString("pb_record_id")); userRecordID != "" {
			return kickTinodePBUser(ctx, app, userRecordID)
		}
	}
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return err
	}
	if link == nil {
		return nil
	}

	control, err := findTinodeUserControlByTinodeUserID(ctx, app, normalized)
	if err != nil {
		return err
	}
	if control != nil && normalizeTinodeDesiredState(control.GetString("desired_state")) == "susp" {
		return applyTinodeUserState(ctx, app, normalized, "susp")
	}

	return kickTinodeUserByStateToggle(ctx, app, normalized)
}

func kickTinodeUserByStateToggle(ctx context.Context, app core.App, tinodeUserID string) error {
	currentState, err := getTinodeUserState(ctx, app, tinodeUserID)
	if err != nil {
		return err
	}
	if currentState == "susp" {
		return applyTinodeUserState(ctx, app, tinodeUserID, "susp")
	}

	if err := applyTinodeUserState(ctx, app, tinodeUserID, "susp"); err != nil {
		return err
	}
	if err := applyTinodeUserState(ctx, app, tinodeUserID, "ok"); err != nil {
		return err
	}
	return nil
}

func getTinodeUserState(ctx context.Context, app core.App, tinodeUserID string) (string, error) {
	tinodeUserID, err := normalizeTinodeUserID(tinodeUserID)
	if err != nil {
		return "", err
	}

	client, err := tinodeLoginAsService(ctx, app)
	if err != nil {
		return "", err
	}
	defer client.Release()
	meta, ctrl, err := client.getDesc(ctx, "me", tinodeUserID, "auth")
	if err != nil {
		return "", err
	}
	if ctrl != nil {
		if ctrl.Code == http.StatusNoContent {
			return "ok", nil
		}
		if ctrl.Code >= 400 {
			return "", fmt.Errorf("tinode get.desc failed: code=%d text=%q", ctrl.Code, ctrl.Text)
		}
	}
	if meta == nil || meta.Desc == nil {
		return "ok", nil
	}
	if state, _ := meta.Desc["status"].(string); strings.TrimSpace(state) != "" {
		return strings.TrimSpace(state), nil
	}
	return "ok", nil
}

func findTinodeUserControlByPBUser(ctx context.Context, app core.App, userRecordID string) (*core.Record, error) {
	record, err := app.FindFirstRecordByFilter(
		tinodeUserControlsCollection,
		"user = {:user}",
		dbx.Params{"user": strings.TrimSpace(userRecordID)},
	)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return nil, err
	}
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	return record, nil
}

func findTinodeUserControlByTinodeUserID(ctx context.Context, app core.App, tinodeUserID string) (*core.Record, error) {
	record, err := app.FindFirstRecordByFilter(
		tinodeUserControlsCollection,
		"tinode_user_id = {:uid}",
		dbx.Params{"uid": strings.TrimSpace(tinodeUserID)},
	)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return nil, err
	}
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	return record, nil
}

func resolveTinodeTopicRef(ctx context.Context, app core.App, topicRef string) (*core.Record, string, error) {
	topicRef = strings.TrimSpace(topicRef)
	if topicRef == "" {
		return nil, "", errors.New("missing topic reference")
	}

	if rec, err := app.FindRecordById(tinodeTopicsCollection, topicRef); err == nil && rec != nil {
		topicID := strings.TrimSpace(rec.GetString("topic_id"))
		if topicID == "" {
			return nil, "", errors.New("tinode topic record has empty topic_id")
		}
		return rec, topicID, nil
	}

	rec, err := app.FindFirstRecordByFilter(
		tinodeTopicsCollection,
		"topic_id = {:topic}",
		dbx.Params{"topic": topicRef},
	)
	if err == nil && rec != nil {
		return rec, strings.TrimSpace(rec.GetString("topic_id")), nil
	}
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return nil, "", err
	}

	return nil, topicRef, nil
}

func resolveTinodeMemberBatchUser(ctx context.Context, app core.App, item tinodeMemberBatchItem) (pbUserID string, tinodeUserID string, err error) {
	req := tinodeMemberUpsertRequest{
		PBCollection: item.PBCollection,
		PBRecordID:   item.PBRecordID,
		TinodeUserID: item.TinodeUserID,
		Mode:         item.Mode,
	}

	tinodeUserID, err = resolveTinodeTargetUserID(ctx, app, req)
	if err != nil {
		return "", "", err
	}

	if strings.TrimSpace(item.PBRecordID) != "" {
		return strings.TrimSpace(item.PBRecordID), tinodeUserID, nil
	}

	if strings.TrimSpace(item.TinodeUserID) != "" {
		normalized, err := normalizeTinodeUserID(item.TinodeUserID)
		if err == nil {
			link, linkErr := app.FindFirstRecordByFilter(
				tinodeLinksCollection,
				"tinode_user_id = {:uid}",
				dbx.Params{"uid": normalized},
			)
			if linkErr == nil && link != nil {
				return strings.TrimSpace(link.GetString("pb_record_id")), tinodeUserID, nil
			}
			if linkErr != nil && !errors.Is(linkErr, sql.ErrNoRows) {
				return "", "", linkErr
			}
		}
	}

	return "", tinodeUserID, nil
}

func upsertTinodeMemberByBatchItem(ctx context.Context, app core.App, topicRecord *core.Record, topicID string, item tinodeMemberBatchItem) (recordID string, directTarget string, err error) {
	pbUserID, tinodeUserID, err := resolveTinodeMemberBatchUser(ctx, app, item)
	if err != nil {
		return "", "", err
	}

	mode := strings.TrimSpace(item.Mode)
	role := strings.ToLower(strings.TrimSpace(item.Role))
	if mode == "" {
		mode = tinodeGivenModeFromRole(role)
	}
	if role == "" {
		role = "member"
	}

	if topicRecord != nil && pbUserID != "" {
		collection, err := app.FindCollectionByNameOrId(tinodeMembersCollection)
		if err != nil {
			return "", "", err
		}

		record, err := app.FindFirstRecordByFilter(
			collection,
			"topic = {:topic} && user = {:user}",
			dbx.Params{"topic": topicRecord.Id, "user": pbUserID},
		)
		if err != nil && !errors.Is(err, sql.ErrNoRows) {
			return "", "", err
		}
		if record == nil || errors.Is(err, sql.ErrNoRows) {
			record = core.NewRecord(collection)
			record.Set("topic", topicRecord.Id)
			record.Set("user", pbUserID)
		}

		record.Set("role", role)
		record.Set("given_mode", mode)
		if strings.HasPrefix(tinodeUserID, "usr") {
			record.Set("tinode_uid", strings.TrimPrefix(tinodeUserID, "usr"))
		}

		if err := app.SaveWithContext(ctx, record); err != nil {
			return "", "", err
		}
		return record.Id, "", nil
	}

	client, err := tinodeLoginAsService(ctx, app)
	if err != nil {
		return "", "", err
	}
	defer client.Release()
	if ctrl, err := client.sub(ctx, topicID, nil); err != nil {
		return "", "", err
	} else if !isTinodeAttachOK(ctrl) {
		return "", "", fmt.Errorf("tinode attach failed: code=%d text=%q", ctrl.Code, ctrl.Text)
	}
	if ctrl, err := client.setSubGiven(ctx, topicID, tinodeUserID, mode); err != nil {
		return "", "", err
	} else if ctrl == nil || ctrl.Code != http.StatusOK {
		return "", "", fmt.Errorf("tinode set.sub failed: code=%d text=%q", ctrl.Code, ctrl.Text)
	}
	return "", tinodeUserID, nil
}

func removeTinodeMemberByBatchItem(ctx context.Context, app core.App, topicRecord *core.Record, topicID string, item tinodeMemberBatchItem) (recordID string, directTarget string, err error) {
	pbUserID, tinodeUserID, err := resolveTinodeMemberBatchUser(ctx, app, item)
	if err != nil {
		return "", "", err
	}

	if topicRecord != nil {
		collection, err := app.FindCollectionByNameOrId(tinodeMembersCollection)
		if err != nil {
			return "", "", err
		}

		var record *core.Record
		if pbUserID != "" {
			record, err = app.FindFirstRecordByFilter(
				collection,
				"topic = {:topic} && user = {:user}",
				dbx.Params{"topic": topicRecord.Id, "user": pbUserID},
			)
		} else {
			record, err = app.FindFirstRecordByFilter(
				collection,
				"topic = {:topic} && tinode_uid = {:uid}",
				dbx.Params{"topic": topicRecord.Id, "uid": strings.TrimPrefix(tinodeUserID, "usr")},
			)
		}
		if err != nil && !errors.Is(err, sql.ErrNoRows) {
			return "", "", err
		}
		if record != nil && !errors.Is(err, sql.ErrNoRows) {
			if err := app.DeleteWithContext(ctx, record); err != nil {
				return "", "", err
			}
			return record.Id, "", nil
		}
	}

	client, err := tinodeLoginAsService(ctx, app)
	if err != nil {
		return "", "", err
	}
	defer client.Release()
	if ctrl, err := client.sub(ctx, topicID, nil); err != nil {
		return "", "", err
	} else if !isTinodeAttachOK(ctrl) {
		return "", "", fmt.Errorf("tinode attach failed: code=%d text=%q", ctrl.Code, ctrl.Text)
	}
	if ctrl, err := client.delSub(ctx, topicID, tinodeUserID); err != nil {
		return "", "", err
	} else if ctrl == nil || ctrl.Code != http.StatusOK {
		return "", "", fmt.Errorf("tinode del.sub failed: code=%d text=%q", ctrl.Code, ctrl.Text)
	}
	return "", tinodeUserID, nil
}

func applyTinodeTopicPatchToRecord(ctx context.Context, app core.App, topicRecord *core.Record, item tinodeTopicPatchItem) error {
	if topicRecord == nil {
		return errors.New("missing tinode topic record")
	}

	changed := false
	if name := strings.TrimSpace(item.Name); name != "" && name != strings.TrimSpace(topicRecord.GetString("name")) {
		topicRecord.Set("name", name)
		changed = true
	}
	if item.PublicInfo != nil {
		topicRecord.Set("public_info", item.PublicInfo)
		changed = true
	}
	if defacs := strings.TrimSpace(item.Defacs); defacs != "" && defacs != strings.TrimSpace(topicRecord.GetString("defacs")) {
		topicRecord.Set("defacs", defacs)
		changed = true
	}
	if ownerID := strings.TrimSpace(item.OwnerUserID); ownerID != "" && ownerID != strings.TrimSpace(topicRecord.GetString("owner")) {
		topicRecord.Set("owner", ownerID)
		changed = true
	}

	if !changed {
		return nil
	}
	return app.SaveWithContext(ctx, topicRecord)
}

func applyDirectTinodeTopicPatch(ctx context.Context, app core.App, topicID string, item tinodeTopicPatchItem) error {
	if strings.TrimSpace(item.OwnerUserID) != "" {
		return errors.New("direct topic patch does not support owner migration; use managed tinode_topics record")
	}

	desc := map[string]any{}
	if name := strings.TrimSpace(item.Name); name != "" {
		public := map[string]any{"fn": name}
		if m, ok := item.PublicInfo.(map[string]any); ok {
			for k, v := range m {
				if k == "" || k == "fn" || v == nil {
					continue
				}
				public[k] = v
			}
		}
		desc["public"] = public
	} else if item.PublicInfo != nil {
		desc["public"] = item.PublicInfo
	}
	if defacs := strings.TrimSpace(item.Defacs); defacs != "" {
		desc["defacs"] = map[string]any{"auth": defacs, "anon": "N"}
	}
	if len(desc) == 0 {
		return nil
	}

	client, err := tinodeLoginAsService(ctx, app)
	if err != nil {
		return err
	}
	defer client.Release()
	if ctrl, err := client.sub(ctx, topicID, nil); err != nil {
		return err
	} else if !isTinodeAttachOK(ctrl) {
		return fmt.Errorf("tinode attach failed: code=%d text=%q", ctrl.Code, ctrl.Text)
	}
	if ctrl, err := client.setDesc(ctx, topicID, desc); err != nil {
		return err
	} else if ctrl == nil || ctrl.Code != http.StatusOK {
		return fmt.Errorf("tinode set.desc failed: code=%d text=%q", ctrl.Code, ctrl.Text)
	}
	return nil
}
