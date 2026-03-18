package main

import "context"

// tinodeClient is the minimal Tinode protocol surface used by the PB control-plane.
//
// Two transports are supported:
// - Long polling over HTTP(S) (legacy, JSON)
// - gRPC MessageLoop (preferred for internal industrial-grade control)
//
// Implementations must preserve Tinode semantics: request IDs match ctrl/meta IDs.
type tinodeClient interface {
	hi(ctx context.Context, userAgent string) (*tinodeCtrl, error)
	login(ctx context.Context, scheme string, secret []byte) (*tinodeCtrl, error)

	sub(ctx context.Context, topic string, set map[string]any) (*tinodeCtrl, error)
	setDesc(ctx context.Context, topic string, desc map[string]any) (*tinodeCtrl, error)
	setSubGiven(ctx context.Context, topic, userID, mode string) (*tinodeCtrl, error)
	delSub(ctx context.Context, topic, userID string) (*tinodeCtrl, error)
	delTopic(ctx context.Context, topic string) (*tinodeCtrl, error)
	setAccountState(ctx context.Context, userID, state string) (*tinodeCtrl, error)
	pub(ctx context.Context, topic string, content any, head map[string]any, noEcho bool, asUser string) (*tinodeCtrl, error)

	getDesc(ctx context.Context, topic, asUser, asAuthLevel string) (*tinodeMeta, *tinodeCtrl, error)
	getSubs(ctx context.Context, topic string, limit int) ([]map[string]any, error)

	Close() error
}
