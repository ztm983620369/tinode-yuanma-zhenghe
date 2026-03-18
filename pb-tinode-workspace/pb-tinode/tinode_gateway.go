package main

import (
	"crypto/rand"
	"crypto/subtle"
	"database/sql"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"net/netip"
	"os"
	"strings"
	"time"

	"github.com/golang-jwt/jwt/v5"
	"github.com/pocketbase/dbx"
	"github.com/pocketbase/pocketbase/core"
	"github.com/pocketbase/pocketbase/tools/router"
)

const (
	tinodeGatewayPrefix    = "/_tinode"
	tinodeLinksCollection  = "tinode_links"
	legacyTinodeLinksTable = "tinode_user_links"
	tinodeNoncesTable      = "tinode_link_nonces"

	envTinodeRestKey        = "TINODE_REST_KEY"
	envTinodeRestAllowedIPs = "TINODE_REST_ALLOWED_IPS"

	envTinodeAllowedAuthCollections = "TINODE_ALLOWED_AUTH_COLLECTIONS"
	envTinodeAllowSuperusers        = "TINODE_ALLOW_SUPERUSERS"
)

type tinodeAuthRequest struct {
	Endpoint   string         `json:"endpoint"`
	Name       string         `json:"name"`
	Record     *tinodeAuthRec `json:"rec,omitempty"`
	Secret     []byte         `json:"secret,omitempty"`
	RemoteAddr string         `json:"addr,omitempty"`
}

type tinodeNewAccount struct {
	Auth    string `json:"auth,omitempty"`
	Anon    string `json:"anon,omitempty"`
	Public  any    `json:"public,omitempty"`
	Trusted any    `json:"trusted,omitempty"`
	Private any    `json:"private,omitempty"`
}

type tinodeAuthResponse struct {
	Err         string            `json:"err,omitempty"`
	Record      *tinodeAuthRec    `json:"rec,omitempty"`
	ByteVal     []byte            `json:"byteval,omitempty"`
	TimeVal     time.Time         `json:"ts,omitempty"`
	BoolVal     bool              `json:"boolval,omitempty"`
	StrSliceVal []string          `json:"strarr,omitempty"`
	NewAcc      *tinodeNewAccount `json:"newacc,omitempty"`
}

type tinodeAuthRec struct {
	Uid      string   `json:"uid,omitempty"`
	AuthLvl  string   `json:"authlvl,omitempty"`
	Features string   `json:"features,omitempty"`
	Tags     []string `json:"tags,omitempty"`

	// Tinode's auth.Rec.State has no json tag -> it is encoded as "State".
	State string `json:"State,omitempty"`

	Private any `json:"private,omitempty"`
}

func ensureTinodeGatewaySchema(app core.App) error {
	key := strings.TrimSpace(getTinodeRestKey())
	if key == "" {
		return fmt.Errorf("%s is required (set it to a random, long value)", envTinodeRestKey)
	}
	if len(key) < 32 {
		return fmt.Errorf("%s is too short (min 32 chars recommended)", envTinodeRestKey)
	}
	if !isURLSafeKey(key) {
		return fmt.Errorf("%s must be URL-safe (allowed: A-Z a-z 0-9 '_' '-'); got invalid characters", envTinodeRestKey)
	}

	if err := ensureTinodeLinksCollection(app); err != nil {
		return err
	}

	if !app.HasTable(tinodeNoncesTable) {
		ddl := fmt.Sprintf(`
CREATE TABLE IF NOT EXISTS {{%s}} (
	nonce             TEXT NOT NULL PRIMARY KEY,
	auth_collection_id TEXT NOT NULL,
	auth_record_id     TEXT NOT NULL,
	created_at         INTEGER NOT NULL,
	expires_at         INTEGER NOT NULL,
	UNIQUE(auth_collection_id, auth_record_id)
);`, tinodeNoncesTable)

		if _, err := app.NonconcurrentDB().NewQuery(ddl).Execute(); err != nil {
			return err
		}
	}

	if err := migrateLegacyTinodeLinks(app); err != nil {
		return err
	}
	if err := backfillTinodeLinkCollection(app); err != nil {
		return err
	}
	if err := ensureTinodeLinksUserIDIndex(app); err != nil {
		return err
	}

	return nil
}

func registerTinodeGatewayRoutes(r *router.Router[*core.RequestEvent]) {
	group := r.Group(tinodeGatewayPrefix)

	group.POST("/auth", handleTinodeAuth)
	group.POST("/link", handleTinodeLink)
	group.POST("/rtagns", handleTinodeRestrictedTagNamespaces)

	// Optional/unsupported endpoints to satisfy Tinode's REST authenticator surface area.
	group.POST("/add", handleTinodeUnsupported)
	group.POST("/upd", handleTinodeUnsupported)
	group.POST("/del", handleTinodeUnsupported)
	group.POST("/gen", handleTinodeUnsupported)
	group.POST("/checkunique", handleTinodeUnsupported)
}

func handleTinodeAuth(e *core.RequestEvent) error {
	if !verifyTinodeRestKey(e) {
		return e.JSON(200, tinodeAuthResponse{Err: "denied"})
	}

	var req tinodeAuthRequest
	if err := e.BindBody(&req); err != nil {
		return e.JSON(200, tinodeAuthResponse{Err: "malformed"})
	}
	if req.Endpoint != "" && req.Endpoint != "auth" {
		return e.JSON(200, tinodeAuthResponse{Err: "malformed"})
	}

	token, err := extractPocketBaseJWT(req.Secret)
	if err != nil {
		return e.JSON(200, tinodeAuthResponse{Err: "malformed"})
	}

	record, pbErr := e.App.FindAuthRecordByToken(token, core.TokenTypeAuth)
	if pbErr != nil {
		code := tinodeErrFromPocketBase(pbErr)
		if code == "internal" {
			e.App.Logger().Error("tinode: pb token validation failed", "err", pbErr)
		}
		return e.JSON(200, tinodeAuthResponse{Err: code})
	}
	if !isAllowedPocketBaseAuthRecord(record) {
		return e.JSON(200, tinodeAuthResponse{Err: "failed"})
	}

	authCollectionId := record.Collection().Id
	authRecordId := record.Id
	desiredState := getDesiredTinodeUserState(e.App, record.Id)

	tinodeUID, err := findTinodeUID(e.App, authCollectionId, authRecordId)
	if err != nil {
		e.App.Logger().Error("tinode: failed to lookup link", "err", err)
		return e.JSON(200, tinodeAuthResponse{Err: "internal"})
	}

	if tinodeUID != "" {
		authLevel := "auth"
		if isTinodeServiceRecord(record) {
			authLevel = getTinodeServiceAuthLevel()
		}

		if err := upsertTinodeLinkRecord(e.App, record, tinodeUID); err != nil {
			e.App.Logger().Error("tinode: failed to refresh link metadata", "err", err)
		}

		return e.JSON(200, tinodeAuthResponse{
			Record: &tinodeAuthRec{
				Uid:      tinodeUID,
				AuthLvl:  authLevel,
				Features: "V",
				State:    func() string {
					if desiredState != "" {
						return desiredState
					}
					return "undef" // force Tinode to validate local user state in DB
				}(),
			},
		})
	}

	tags := buildTinodeTags(record)
	public := buildTinodePublic(record)
	linkNonce, err := upsertLinkNonce(e.App, authCollectionId, authRecordId, 10*time.Minute)
	if err != nil {
		e.App.Logger().Error("tinode: failed to create link nonce", "err", err)
		return e.JSON(200, tinodeAuthResponse{Err: "internal"})
	}

	return e.JSON(200, tinodeAuthResponse{
		Record: &tinodeAuthRec{
			AuthLvl:  func() string {
				if isTinodeServiceRecord(record) {
					return getTinodeServiceAuthLevel()
				}
				return "auth"
			}(),
			Features: "V",
			Tags:     tags,
			State:    func() string {
				if desiredState != "" {
					return desiredState
				}
				return "ok"
			}(),
			Private: map[string]any{
				"pbCollectionId": authCollectionId,
				"pbRecordId":     authRecordId,
				"linkNonce":      linkNonce,
			},
		},
		NewAcc: &tinodeNewAccount{
			Auth:   "JRWPA",
			Anon:   "N",
			Public: public,
		},
	})
}

func handleTinodeLink(e *core.RequestEvent) error {
	if !verifyTinodeRestKey(e) {
		return e.JSON(200, tinodeAuthResponse{Err: "denied"})
	}

	var req tinodeAuthRequest
	if err := e.BindBody(&req); err != nil {
		return e.JSON(200, tinodeAuthResponse{Err: "malformed"})
	}
	if req.Endpoint != "" && req.Endpoint != "link" {
		return e.JSON(200, tinodeAuthResponse{Err: "malformed"})
	}
	if req.Record == nil || strings.TrimSpace(req.Record.Uid) == "" {
		return e.JSON(200, tinodeAuthResponse{Err: "malformed"})
	}

	token, err := extractPocketBaseJWT(req.Secret)
	if err != nil {
		return e.JSON(200, tinodeAuthResponse{Err: "malformed"})
	}

	authRecord, pbErr := e.App.FindAuthRecordByToken(token, core.TokenTypeAuth)
	if pbErr != nil {
		code := tinodeErrFromPocketBase(pbErr)
		if code == "internal" {
			e.App.Logger().Error("tinode: pb token validation failed (link)", "err", pbErr)
		}
		return e.JSON(200, tinodeAuthResponse{Err: code})
	}
	if !isAllowedPocketBaseAuthRecord(authRecord) {
		return e.JSON(200, tinodeAuthResponse{Err: "failed"})
	}

	authCollectionId := authRecord.Collection().Id
	authRecordId := authRecord.Id

	tinodeUID := strings.TrimSpace(req.Record.Uid)
	if err := validateTinodeUID(tinodeUID); err != nil {
		return e.JSON(200, tinodeAuthResponse{Err: "malformed"})
	}

	linkNonce, err := getPrivateString(req.Record.Private, "linkNonce")
	if err != nil {
		return e.JSON(200, tinodeAuthResponse{Err: "malformed"})
	}
	if linkNonce == "" {
		return e.JSON(200, tinodeAuthResponse{Err: "failed"})
	}

	existingUID, err := findTinodeUID(e.App, authCollectionId, authRecordId)
	if err != nil {
		e.App.Logger().Error("tinode: failed to lookup link (link)", "err", err)
		return e.JSON(200, tinodeAuthResponse{Err: "internal"})
	}
	if existingUID != "" {
		if existingUID == tinodeUID {
			return e.JSON(200, tinodeAuthResponse{})
		}
		return e.JSON(200, tinodeAuthResponse{Err: "duplicate value"})
	}

	otherAuthCollectionId, otherAuthRecordId, err := findPocketBaseIdentityByTinodeUID(e.App, tinodeUID)
	if err != nil {
		e.App.Logger().Error("tinode: failed to lookup reverse link", "err", err)
		return e.JSON(200, tinodeAuthResponse{Err: "internal"})
	}
	if otherAuthRecordId != "" && (otherAuthCollectionId != authCollectionId || otherAuthRecordId != authRecordId) {
		return e.JSON(200, tinodeAuthResponse{Err: "duplicate value"})
	}

	ok, err := consumeLinkNonce(e.App, linkNonce, authCollectionId, authRecordId)
	if err != nil {
		e.App.Logger().Error("tinode: failed to consume link nonce", "err", err)
		return e.JSON(200, tinodeAuthResponse{Err: "internal"})
	}
	if !ok {
		return e.JSON(200, tinodeAuthResponse{Err: "failed"})
	}

	if err := insertTinodeLink(e.App, authCollectionId, authRecordId, tinodeUID); err != nil {
		if isLikelyUniqueConstraintError(err) {
			return e.JSON(200, tinodeAuthResponse{Err: "duplicate value"})
		}
		e.App.Logger().Error("tinode: failed to insert link", "err", err)
		return e.JSON(200, tinodeAuthResponse{Err: "internal"})
	}

	return e.JSON(200, tinodeAuthResponse{})
}

func handleTinodeRestrictedTagNamespaces(e *core.RequestEvent) error {
	if !verifyTinodeRestKey(e) {
		return e.JSON(200, tinodeAuthResponse{Err: "denied"})
	}

	return e.JSON(200, tinodeAuthResponse{
		StrSliceVal: []string{"email", "pb"},
	})
}

func handleTinodeUnsupported(e *core.RequestEvent) error {
	if !verifyTinodeRestKey(e) {
		return e.JSON(200, tinodeAuthResponse{Err: "denied"})
	}
	return e.JSON(200, tinodeAuthResponse{Err: "unsupported"})
}

func getTinodeRestKey() string {
	return strings.TrimSpace(os.Getenv(envTinodeRestKey))
}

func isAllowedPocketBaseAuthRecord(record *core.Record) bool {
	if record == nil {
		return false
	}

	allowSuperusers := strings.EqualFold(strings.TrimSpace(os.Getenv(envTinodeAllowSuperusers)), "true")
	if record.IsSuperuser() && !allowSuperusers {
		return false
	}

	allowed := strings.TrimSpace(os.Getenv(envTinodeAllowedAuthCollections))
	if allowed == "" {
		return true
	}

	collectionName := strings.ToLower(record.Collection().Name)
	collectionId := strings.ToLower(record.Collection().Id)
	for _, item := range strings.Split(allowed, ",") {
		item = strings.ToLower(strings.TrimSpace(item))
		if item == "" {
			continue
		}
		if item == collectionName || item == collectionId {
			return true
		}
	}

	return false
}

func verifyTinodeRestKey(e *core.RequestEvent) bool {
	if !isAllowedTinodeCallerIP(e) {
		return false
	}

	expected := getTinodeRestKey()
	if expected == "" {
		return false
	}
	given := e.Request.URL.Query().Get("key")
	if given == "" {
		return false
	}
	if len(given) != len(expected) {
		return false
	}
	return subtle.ConstantTimeCompare([]byte(given), []byte(expected)) == 1
}

func isAllowedTinodeCallerIP(e *core.RequestEvent) bool {
	allowed := strings.TrimSpace(os.Getenv(envTinodeRestAllowedIPs))
	if allowed == "" {
		allowed = "127.0.0.1,::1"
	}

	remote := normalizeIP(e.RemoteIP())
	if remote == "" {
		return false
	}

	for _, item := range strings.Split(allowed, ",") {
		if normalizeIP(item) == remote {
			return true
		}
	}

	return false
}

func normalizeIP(value string) string {
	value = strings.TrimSpace(value)
	if value == "" {
		return ""
	}
	addr, err := netip.ParseAddr(value)
	if err != nil {
		return ""
	}
	return addr.StringExpanded()
}

func isURLSafeKey(s string) bool {
	for i := 0; i < len(s); i++ {
		ch := s[i]
		if (ch >= 'a' && ch <= 'z') ||
			(ch >= 'A' && ch <= 'Z') ||
			(ch >= '0' && ch <= '9') ||
			ch == '-' || ch == '_' {
			continue
		}
		return false
	}
	return true
}

func extractPocketBaseJWT(secret []byte) (string, error) {
	if len(secret) == 0 {
		return "", errors.New("missing secret")
	}
	trimmed := strings.TrimSpace(string(secret))
	if trimmed == "" {
		return "", errors.New("empty secret")
	}
	// Guardrails to avoid abuse (JWTs are typically a few hundred bytes).
	if len(trimmed) > 8192 {
		return "", errors.New("secret too long")
	}
	return trimmed, nil
}

func tinodeErrFromPocketBase(err error) string {
	if err == nil {
		return ""
	}

	if errors.Is(err, jwt.ErrTokenExpired) {
		return "expired"
	}

	// Token parsing / validation errors should not leak details.
	if errors.Is(err, jwt.ErrTokenMalformed) ||
		errors.Is(err, jwt.ErrTokenSignatureInvalid) ||
		errors.Is(err, jwt.ErrTokenUnverifiable) ||
		errors.Is(err, jwt.ErrTokenInvalidClaims) ||
		errors.Is(err, jwt.ErrTokenNotValidYet) {
		return "failed"
	}

	if errors.Is(err, sql.ErrNoRows) {
		return "failed"
	}

	msg := strings.ToLower(err.Error())
	if strings.Contains(msg, "missing token") || strings.Contains(msg, "missing or invalid token claims") {
		return "malformed"
	}
	if strings.Contains(msg, "invalid token type") {
		return "failed"
	}

	return "internal"
}

func validateTinodeUID(uid string) error {
	// Tinode Uid marshals as 11-char unpadded base64url string.
	// Example: "Aq3fC8d9E1g"
	if len(uid) != 11 {
		return errors.New("invalid uid length")
	}
	for i := 0; i < len(uid); i++ {
		ch := uid[i]
		if (ch >= 'a' && ch <= 'z') || (ch >= 'A' && ch <= 'Z') || (ch >= '0' && ch <= '9') || ch == '-' || ch == '_' {
			continue
		}
		return errors.New("invalid uid character")
	}
	return nil
}

func buildTinodePublic(record *core.Record) map[string]any {
	public := map[string]any{}

	name := strings.TrimSpace(record.GetString("name"))
	if name == "" {
		name = strings.TrimSpace(record.Email())
	}
	if name != "" {
		public["fn"] = name
	}

	return public
}

func buildTinodeTags(record *core.Record) []string {
	var tags []string

	if email := strings.TrimSpace(record.Email()); email != "" {
		tags = append(tags, "email:"+strings.ToLower(email))
	}

	tags = append(tags, "pb:"+record.Id)
	return tags
}

func findTinodeUID(app core.App, authCollectionId, authRecordId string) (string, error) {
	record, err := app.FindFirstRecordByFilter(
		tinodeLinksCollection,
		"pb_collection_id = {:cid} && pb_record_id = {:rid}",
		dbx.Params{"cid": authCollectionId, "rid": authRecordId},
	)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return "", nil
		}
		return "", err
	}

	return strings.TrimSpace(record.GetString("tinode_uid")), nil
}

func findPocketBaseIdentityByTinodeUID(app core.App, tinodeUID string) (authCollectionId, authRecordId string, err error) {
	record, err := app.FindFirstRecordByFilter(
		tinodeLinksCollection,
		"tinode_uid = {:uid}",
		dbx.Params{"uid": tinodeUID},
	)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return "", "", nil
		}
		return "", "", err
	}

	return strings.TrimSpace(record.GetString("pb_collection_id")), strings.TrimSpace(record.GetString("pb_record_id")), nil
}

func insertTinodeLink(app core.App, authCollectionId, authRecordId, tinodeUID string) error {
	authRecord, err := app.FindRecordById(authCollectionId, authRecordId)
	if err != nil {
		return err
	}

	return upsertTinodeLinkRecord(app, authRecord, tinodeUID)
}

func isLikelyUniqueConstraintError(err error) bool {
	if err == nil {
		return false
	}

	// dbx doesn't currently expose portable constraint helpers for all drivers.
	// The text check is acceptable here because we treat false positives as "duplicate value".
	msg := strings.ToLower(err.Error())
	return strings.Contains(msg, "unique constraint") || strings.Contains(msg, "constraint failed") || strings.Contains(msg, "duplicate")
}

func upsertLinkNonce(app core.App, authCollectionId, authRecordId string, ttl time.Duration) (string, error) {
	now := time.Now().UTC()
	nowUnix := now.Unix()
	expiresUnix := now.Add(ttl).Unix()

	for attempt := 0; attempt < 2; attempt++ {
		nonce, err := generateNonce(32)
		if err != nil {
			return "", err
		}

		res, err := app.NonconcurrentDB().
			NewQuery(fmt.Sprintf(
				"INSERT OR IGNORE INTO {{%s}} (nonce, auth_collection_id, auth_record_id, created_at, expires_at) VALUES ({:nonce}, {:cid}, {:rid}, {:created}, {:expires})",
				tinodeNoncesTable,
			)).
			Bind(dbx.Params{
				"nonce":   nonce,
				"cid":     authCollectionId,
				"rid":     authRecordId,
				"created": nowUnix,
				"expires": expiresUnix,
			}).
			Execute()
		if err != nil {
			return "", err
		}

		affected, _ := res.RowsAffected()
		if affected > 0 {
			return nonce, nil
		}

		// Already exists for this PB identity. Reuse if it's still valid.
		existing := struct {
			Nonce     string `db:"nonce"`
			ExpiresAt int64  `db:"expires_at"`
		}{}
		err = app.ConcurrentDB().
			NewQuery(fmt.Sprintf(
				"SELECT nonce, expires_at FROM {{%s}} WHERE auth_collection_id={:cid} AND auth_record_id={:rid} LIMIT 1",
				tinodeNoncesTable,
			)).
			Bind(dbx.Params{"cid": authCollectionId, "rid": authRecordId}).
			One(&existing)
		if err != nil {
			if errors.Is(err, sql.ErrNoRows) {
				continue
			}
			return "", err
		}

		if existing.Nonce != "" && existing.ExpiresAt > nowUnix {
			return existing.Nonce, nil
		}

		// Expired nonce. Best-effort cleanup and retry once.
		_, _ = app.NonconcurrentDB().
			NewQuery(fmt.Sprintf(
				"DELETE FROM {{%s}} WHERE auth_collection_id={:cid} AND auth_record_id={:rid} AND expires_at <= {:now}",
				tinodeNoncesTable,
			)).
			Bind(dbx.Params{"cid": authCollectionId, "rid": authRecordId, "now": nowUnix}).
			Execute()
	}

	return "", errors.New("failed to allocate link nonce")
}

func consumeLinkNonce(app core.App, nonce, authCollectionId, authRecordId string) (bool, error) {
	now := time.Now().UTC().Unix()

	res, err := app.NonconcurrentDB().
		NewQuery(fmt.Sprintf(
			"DELETE FROM {{%s}} WHERE nonce={:nonce} AND auth_collection_id={:cid} AND auth_record_id={:rid} AND expires_at > {:now}",
			tinodeNoncesTable,
		)).
		Bind(dbx.Params{
			"nonce": nonce,
			"cid":   authCollectionId,
			"rid":   authRecordId,
			"now":   now,
		}).
		Execute()
	if err != nil {
		return false, err
	}

	affected, _ := res.RowsAffected()
	return affected > 0, nil
}

func generateNonce(size int) (string, error) {
	buf := make([]byte, size)
	if _, err := io.ReadFull(rand.Reader, buf); err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(buf), nil
}

func getPrivateString(private any, key string) (string, error) {
	if private == nil {
		return "", nil
	}
	m, ok := private.(map[string]any)
	if !ok {
		return "", errors.New("private is not an object")
	}
	v, ok := m[key]
	if !ok || v == nil {
		return "", nil
	}
	s, ok := v.(string)
	if !ok {
		return "", errors.New("private key is not a string")
	}
	return strings.TrimSpace(s), nil
}

func ensureTinodeLinksCollection(app core.App) error {
	collection, err := app.FindCollectionByNameOrId(tinodeLinksCollection)
	if err != nil || collection == nil {
		collection = core.NewBaseCollection(tinodeLinksCollection)
	}

	changed := false
	changed = ensureTinodeLinkField(collection, &core.TextField{
		Name:     "pb_collection_id",
		Required: true,
		Min:      1,
		Max:      64,
	}) || changed
	changed = ensureTinodeLinkField(collection, &core.TextField{
		Name:     "pb_collection_name",
		Required: true,
		Min:      1,
		Max:      128,
	}) || changed
	changed = ensureTinodeLinkField(collection, &core.TextField{
		Name:     "pb_record_id",
		Required: true,
		Min:      1,
		Max:      64,
	}) || changed
	changed = ensureTinodeLinkField(collection, &core.TextField{
		Name: "pb_identity",
		Max:  255,
	}) || changed
	changed = ensureTinodeLinkField(collection, &core.BoolField{
		Name: "pb_is_superuser",
	}) || changed
	changed = ensureTinodeLinkField(collection, &core.TextField{
		Name:        "tinode_uid",
		Required:    true,
		Min:         11,
		Max:         32,
		Pattern:     `^[A-Za-z0-9_-]+$`,
		Presentable: true,
	}) || changed
	changed = ensureTinodeLinkField(collection, &core.TextField{
		Name:        "tinode_user_id",
		Required:    true,
		Min:         14,
		Max:         35,
		Pattern:     `^usr[A-Za-z0-9_-]+$`,
		Presentable: true,
	}) || changed
	changed = ensureTinodeLinkField(collection, &core.TextField{
		Name: "notes",
		Max:  5000,
	}) || changed

	if collection.GetIndex("idx_unique_tinode_links_auth") == "" {
		collection.AddIndex("idx_unique_tinode_links_auth", true, "`pb_collection_id`, `pb_record_id`", "")
		changed = true
	}
	if collection.GetIndex("idx_unique_tinode_links_uid") == "" {
		collection.AddIndex("idx_unique_tinode_links_uid", true, "`tinode_uid`", "")
		changed = true
	}
	if collection.GetIndex("idx_tinode_links_identity") == "" {
		collection.AddIndex("idx_tinode_links_identity", false, "`pb_identity`", "")
		changed = true
	}

	if !changed {
		return nil
	}

	return app.Save(collection)
}

func migrateLegacyTinodeLinks(app core.App) error {
	if !app.HasTable(legacyTinodeLinksTable) {
		return nil
	}

	rows := []struct {
		AuthCollectionId string `db:"auth_collection_id"`
		AuthRecordId     string `db:"auth_record_id"`
		TinodeUID        string `db:"tinode_uid"`
	}{}

	if err := app.ConcurrentDB().
		NewQuery(fmt.Sprintf("SELECT auth_collection_id, auth_record_id, tinode_uid FROM {{%s}}", legacyTinodeLinksTable)).
		All(&rows); err != nil {
		return err
	}

	for _, row := range rows {
		existingUID, err := findTinodeUID(app, row.AuthCollectionId, row.AuthRecordId)
		if err != nil {
			return err
		}
		if existingUID != "" {
			continue
		}

		record, err := app.FindRecordById(row.AuthCollectionId, row.AuthRecordId)
		if err != nil {
			continue
		}

		if err := upsertTinodeLinkRecord(app, record, row.TinodeUID); err != nil && !isLikelyUniqueConstraintError(err) {
			return err
		}
	}

	return nil
}

func upsertTinodeLinkRecord(app core.App, authRecord *core.Record, tinodeUID string) error {
	if authRecord == nil {
		return errors.New("missing auth record")
	}

	collection, err := app.FindCollectionByNameOrId(tinodeLinksCollection)
	if err != nil {
		return err
	}

	linkRecord, err := app.FindFirstRecordByFilter(
		collection,
		"pb_collection_id = {:cid} && pb_record_id = {:rid}",
		dbx.Params{
			"cid": authRecord.Collection().Id,
			"rid": authRecord.Id,
		},
	)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return err
	}
	if errors.Is(err, sql.ErrNoRows) || linkRecord == nil {
		linkRecord = core.NewRecord(collection)
	}

	linkRecord.Set("pb_collection_id", authRecord.Collection().Id)
	linkRecord.Set("pb_collection_name", authRecord.Collection().Name)
	linkRecord.Set("pb_record_id", authRecord.Id)
	linkRecord.Set("pb_identity", extractPocketBaseIdentity(authRecord))
	linkRecord.Set("pb_is_superuser", authRecord.IsSuperuser())
	linkRecord.Set("tinode_uid", tinodeUID)
	linkRecord.Set("tinode_user_id", formatTinodeUserID(tinodeUID))

	return app.Save(linkRecord)
}

func extractPocketBaseIdentity(record *core.Record) string {
	if record == nil {
		return ""
	}

	if email := strings.TrimSpace(record.Email()); email != "" {
		return strings.ToLower(email)
	}

	for _, key := range []string{"username", "name"} {
		if value := strings.TrimSpace(record.GetString(key)); value != "" {
			return value
		}
	}

	return record.Id
}

func ensureTinodeLinkField(collection *core.Collection, field core.Field) bool {
	if collection.Fields.GetByName(field.GetName()) != nil {
		return false
	}
	collection.Fields.Add(field)
	return true
}

func backfillTinodeLinkCollection(app core.App) error {
	records, err := app.FindAllRecords(tinodeLinksCollection)
	if err != nil {
		return err
	}

	for _, record := range records {
		tinodeUID := strings.TrimSpace(record.GetString("tinode_uid"))
		if tinodeUID == "" {
			continue
		}

		expectedUserID := formatTinodeUserID(tinodeUID)
		if strings.TrimSpace(record.GetString("tinode_user_id")) == expectedUserID {
			continue
		}

		record.Set("tinode_user_id", expectedUserID)
		if err := app.Save(record); err != nil {
			return err
		}
	}

	return nil
}

func ensureTinodeLinksUserIDIndex(app core.App) error {
	collection, err := app.FindCollectionByNameOrId(tinodeLinksCollection)
	if err != nil || collection == nil {
		return err
	}

	if collection.GetIndex("idx_unique_tinode_links_user_id") != "" {
		return nil
	}

	collection.AddIndex("idx_unique_tinode_links_user_id", true, "`tinode_user_id`", "")
	return app.Save(collection)
}

func formatTinodeUserID(tinodeUID string) string {
	tinodeUID = strings.TrimSpace(tinodeUID)
	if strings.HasPrefix(tinodeUID, "usr") {
		return tinodeUID
	}
	return "usr" + tinodeUID
}
