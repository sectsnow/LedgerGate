package app

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"strings"
	"time"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

const responsesRouteTTL = 24 * time.Hour

var (
	errResponsesRouteUnknown = errors.New("Responses 会话归属未知或已过期，请新建会话")
	errResponsesRouteChanged = errors.New("Responses 会话归属与当前路由不一致")
)

// 仅保存不可逆标识摘要和路由元数据，不保留会话正文或上游响应正文。
type responsesRoute struct {
	KeyID              uint      `gorm:"primaryKey;autoIncrement:false"`
	Model              string    `gorm:"primaryKey;size:255"`
	Kind               string    `gorm:"primaryKey;size:16"`
	TokenHash          string    `gorm:"primaryKey;size:64;index"`
	ChannelID          uint      `gorm:"index"`
	UpstreamModel      string    `gorm:"size:255"`
	UpstreamProto      string    `gorm:"size:16"`
	ChannelFingerprint string    `gorm:"size:64"`
	ExpiresAt          time.Time `gorm:"index"`
	UpdatedAt          time.Time
}

type responsesRouteInput struct {
	PreviousID     string
	ConversationID string
}

type responsesRouteOwner struct {
	ChannelID          uint
	UpstreamModel      string
	UpstreamProto      string
	ChannelFingerprint string
}

func responseConversationID(value any) string {
	switch v := value.(type) {
	case string:
		return strings.TrimSpace(v)
	case map[string]any:
		return strings.TrimSpace(str(v["id"]))
	default:
		return ""
	}
}

func responsesRouteDigest(value string) string {
	hash := sha256.Sum256([]byte(value))
	return hex.EncodeToString(hash[:])
}

func responsesChannelFingerprint(channel Channel) string {
	accountID, keyID := uint(0), int64(0)
	if channel.AccountID != nil {
		accountID = *channel.AccountID
	}
	if channel.UpstreamKeyID != nil {
		keyID = *channel.UpstreamKeyID
	}
	return responsesRouteDigest(fmt.Sprintf("%d\x00%d\x00%d\x00%s\x00%s\x00%s\x00%v", channel.ID, accountID, keyID, channel.BaseURL, channel.APIKey, channel.Protocol, channel.supportedProtocols()))
}

func responseRouteInput(body object) responsesRouteInput {
	return responsesRouteInput{
		PreviousID:     strings.TrimSpace(str(body["previous_response_id"])),
		ConversationID: responseConversationID(body["conversation"]),
	}
}

func lookupResponsesRoute(db *gorm.DB, keyID uint, model string, input responsesRouteInput, now time.Time) (*responsesRouteOwner, error) {
	var owner *responsesRouteOwner
	for _, ref := range []struct{ kind, value string }{{"response", input.PreviousID}, {"conversation", input.ConversationID}} {
		if ref.value == "" {
			continue
		}
		var row responsesRoute
		err := db.Where("key_id = ? AND model = ? AND kind = ? AND token_hash = ?", keyID, model, ref.kind, responsesRouteDigest(ref.value)).First(&row).Error
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, errResponsesRouteUnknown
		}
		if err != nil {
			return nil, err
		}
		if !now.Before(row.ExpiresAt) {
			return nil, errResponsesRouteUnknown
		}
		if row.ChannelID == 0 {
			return nil, errResponsesRouteChanged
		}
		current := &responsesRouteOwner{ChannelID: row.ChannelID, UpstreamModel: row.UpstreamModel, UpstreamProto: row.UpstreamProto, ChannelFingerprint: row.ChannelFingerprint}
		if owner != nil && *owner != *current {
			return nil, errResponsesRouteChanged
		}
		owner = current
	}
	return owner, nil
}

func saveResponsesRoute(db *gorm.DB, keyID uint, model string, input responsesRouteInput, result completion, item candidate, protocol string, now time.Time) error {
	refs := []struct{ kind, value string }{
		{"response", result.ID},
		{"conversation", input.ConversationID},
	}
	if result.ConversationID != "" && result.ConversationID != input.ConversationID {
		refs = append(refs, struct{ kind, value string }{"conversation", result.ConversationID})
	}
	var rows []responsesRoute
	fingerprint := responsesChannelFingerprint(item.Channel)
	for _, ref := range refs {
		if ref.value != "" {
			rows = append(rows, responsesRoute{
				KeyID: keyID, Model: model, Kind: ref.kind, TokenHash: responsesRouteDigest(ref.value),
				ChannelID: item.Channel.ID, UpstreamModel: item.Route.Model, UpstreamProto: protocol, ChannelFingerprint: fingerprint,
				ExpiresAt: now.Add(responsesRouteTTL), UpdatedAt: now,
			})
		}
	}
	if len(rows) == 0 {
		return nil
	}
	// 同一条 SQL 保存整次响应的归属，并保留并发冲突的标记。
	return db.Clauses(clause.OnConflict{
		Columns: []clause.Column{{Name: "key_id"}, {Name: "model"}, {Name: "kind"}, {Name: "token_hash"}},
		DoUpdates: clause.Assignments(map[string]any{
			"channel_id": gorm.Expr(`CASE WHEN channel_id = excluded.channel_id AND upstream_model = excluded.upstream_model
				AND upstream_proto = excluded.upstream_proto AND channel_fingerprint = excluded.channel_fingerprint
				THEN channel_id ELSE 0 END`),
			"expires_at": gorm.Expr("excluded.expires_at"),
			"updated_at": gorm.Expr("excluded.updated_at"),
		}),
	}).Create(&rows).Error
}
