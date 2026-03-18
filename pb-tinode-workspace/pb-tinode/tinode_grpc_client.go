package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/tinode/chat/pbx"
	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials/insecure"
)

const (
	// Env var used by pb-tinode to dial Tinode's gRPC MessageLoop endpoint.
	// Value format: "host:port" or ":port" (defaults to 127.0.0.1).
	envTinodeGrpcAddr = "TINODE_GRPC_ADDR"
)

type tinodeGRPCClient struct {
	conn   *grpc.ClientConn
	stream pbx.Node_MessageLoopClient

	cancel context.CancelFunc

	recvCh chan *pbx.ServerMsg

	sendMu   sync.Mutex
	nextMsg  atomic.Int64
	fatalErr atomic.Value // error
}

func normalizeGrpcAddr(addr string) (string, error) {
	addr = strings.TrimSpace(addr)
	if addr == "" {
		return "", errors.New("empty grpc addr")
	}
	if strings.HasPrefix(addr, "unix:") {
		return "", errors.New("unix sockets are not supported for gRPC client dialing")
	}
	if strings.HasPrefix(addr, ":") {
		addr = "127.0.0.1" + addr
	}
	host, port, err := net.SplitHostPort(addr)
	if err != nil {
		return "", fmt.Errorf("invalid grpc addr %q: %w", addr, err)
	}
	if strings.TrimSpace(host) == "" {
		return "", fmt.Errorf("invalid grpc addr %q: empty host", addr)
	}
	if strings.TrimSpace(port) == "" {
		return "", fmt.Errorf("invalid grpc addr %q: empty port", addr)
	}
	return addr, nil
}

func newTinodeGRPCClient(ctx context.Context, grpcAddr string) (*tinodeGRPCClient, error) {
	grpcAddr, err := normalizeGrpcAddr(grpcAddr)
	if err != nil {
		return nil, err
	}

	// Dial with a bounded timeout even if caller provides a context without deadline.
	dialCtx, cancelDial := context.WithTimeout(ctx, 5*time.Second)
	defer cancelDial()

	conn, err := grpc.DialContext(
		dialCtx,
		grpcAddr,
		grpc.WithTransportCredentials(insecure.NewCredentials()),
		grpc.WithBlock(),
	)
	if err != nil {
		return nil, fmt.Errorf("tinode grpc dial failed (%s): %w", grpcAddr, err)
	}

	streamCtx, cancelStream := context.WithCancel(context.Background())
	stream, err := pbx.NewNodeClient(conn).MessageLoop(streamCtx)
	if err != nil {
		_ = conn.Close()
		cancelStream()
		return nil, fmt.Errorf("tinode grpc MessageLoop failed: %w", err)
	}

	c := &tinodeGRPCClient{
		conn:   conn,
		stream: stream,
		cancel: cancelStream,
		recvCh: make(chan *pbx.ServerMsg, 128),
	}
	go c.recvLoop()
	return c, nil
}

func (c *tinodeGRPCClient) recvLoop() {
	defer close(c.recvCh)
	for {
		msg, err := c.stream.Recv()
		if err != nil {
			c.fatalErr.Store(err)
			return
		}
		c.recvCh <- msg
	}
}

func (c *tinodeGRPCClient) Close() error {
	if c == nil {
		return nil
	}
	if c.cancel != nil {
		c.cancel()
	}
	if c.conn != nil {
		return c.conn.Close()
	}
	return nil
}

func (c *tinodeGRPCClient) nextID() string {
	return fmt.Sprintf("%d", c.nextMsg.Add(1))
}

func (c *tinodeGRPCClient) send(pkt *pbx.ClientMsg) error {
	if c == nil || c.stream == nil {
		return errors.New("tinode grpc client is not connected")
	}
	if errAny := c.fatalErr.Load(); errAny != nil {
		return fmt.Errorf("tinode grpc stream is closed: %w", errAny.(error))
	}
	c.sendMu.Lock()
	defer c.sendMu.Unlock()
	if err := c.stream.Send(pkt); err != nil {
		c.fatalErr.Store(err)
		return err
	}
	return nil
}

func decodeByteMap(in map[string][]byte) map[string]any {
	if len(in) == 0 {
		return nil
	}
	out := make(map[string]any, len(in))
	for k, raw := range in {
		if len(raw) == 0 {
			continue
		}
		var v any
		if err := json.Unmarshal(raw, &v); err != nil {
			// Best-effort: preserve the raw JSON string for debugging.
			out[k] = strings.TrimSpace(string(raw))
			continue
		}
		out[k] = v
	}
	return out
}

func jsonBytes(v any) []byte {
	if v == nil {
		return nil
	}
	raw, _ := json.Marshal(v)
	return raw
}

func jsonFromBytes(raw []byte) any {
	if len(raw) == 0 {
		return nil
	}
	var v any
	if err := json.Unmarshal(raw, &v); err != nil {
		return nil
	}
	return v
}

func parseAuthLevelString(level string) pbx.AuthLevel {
	switch strings.ToLower(strings.TrimSpace(level)) {
	case "", "none":
		return pbx.AuthLevel_NONE
	case "anon":
		return pbx.AuthLevel_ANON
	case "auth":
		return pbx.AuthLevel_AUTH
	case "root":
		return pbx.AuthLevel_ROOT
	default:
		return pbx.AuthLevel_NONE
	}
}

func tinodeModeAnd(want, given string) string {
	wMask := tinodeParseModeMask(want)
	gMask := tinodeParseModeMask(given)
	if wMask == 0 || gMask == 0 {
		// Either explicit "N" (0) or invalid/empty -> treat as none for intersection.
		return "N"
	}
	return tinodeModeMaskString(wMask & gMask)
}

func tinodeParseModeMask(mode string) uint16 {
	mode = strings.TrimSpace(mode)
	if mode == "" {
		return 0
	}
	if strings.EqualFold(mode, "N") {
		return 0
	}
	var mask uint16
	for i := 0; i < len(mode); i++ {
		switch mode[i] {
		case 'J', 'j':
			mask |= 1 << 0
		case 'R', 'r':
			mask |= 1 << 1
		case 'W', 'w':
			mask |= 1 << 2
		case 'P', 'p':
			mask |= 1 << 3
		case 'A', 'a':
			mask |= 1 << 4
		case 'S', 's':
			mask |= 1 << 5
		case 'D', 'd':
			mask |= 1 << 6
		case 'O', 'o':
			mask |= 1 << 7
		case 'N', 'n':
			return 0
		default:
			// Invalid char -> be strict: treat as none.
			return 0
		}
	}
	return mask
}

func tinodeModeMaskString(mask uint16) string {
	if mask == 0 {
		return "N"
	}
	out := make([]byte, 0, 8)
	for i, ch := range []byte{'J', 'R', 'W', 'P', 'A', 'S', 'D', 'O'} {
		if mask&(1<<uint16(i)) != 0 {
			out = append(out, ch)
		}
	}
	if len(out) == 0 {
		return "N"
	}
	return string(out)
}

func topicDescToMap(desc *pbx.TopicDesc) map[string]any {
	if desc == nil {
		return nil
	}
	out := map[string]any{}

	if desc.CreatedAt > 0 {
		out["created"] = time.UnixMilli(desc.CreatedAt).UTC()
	}
	if desc.UpdatedAt > 0 {
		out["updated"] = time.UnixMilli(desc.UpdatedAt).UTC()
	}
	if desc.TouchedAt > 0 {
		out["touched"] = time.UnixMilli(desc.TouchedAt).UTC()
	}

	if strings.TrimSpace(desc.State) != "" {
		// Tinode JSON uses "state"; pb-tinode historically reads "status" for 'me' topic.
		out["state"] = strings.TrimSpace(desc.State)
		out["status"] = strings.TrimSpace(desc.State)
	}

	out["online"] = desc.Online
	out["chan"] = desc.IsChan

	if desc.Defacs != nil {
		out["defacs"] = map[string]any{
			"auth": strings.TrimSpace(desc.Defacs.Auth),
			"anon": strings.TrimSpace(desc.Defacs.Anon),
		}
	}
	if desc.Acs != nil {
		want := strings.TrimSpace(desc.Acs.Want)
		given := strings.TrimSpace(desc.Acs.Given)
		out["acs"] = map[string]any{
			"want":  want,
			"given": given,
			"mode":  tinodeModeAnd(want, given),
		}
	}

	if desc.SeqId != 0 {
		out["seq"] = int(desc.SeqId)
	}
	if desc.ReadId != 0 {
		out["read"] = int(desc.ReadId)
	}
	if desc.RecvId != 0 {
		out["recv"] = int(desc.RecvId)
	}
	if desc.DelId != 0 {
		out["clear"] = int(desc.DelId)
	}

	if v := jsonFromBytes(desc.Public); v != nil {
		out["public"] = v
	}
	if v := jsonFromBytes(desc.Trusted); v != nil {
		out["trusted"] = v
	}
	if v := jsonFromBytes(desc.Private); v != nil {
		out["private"] = v
	}

	if desc.LastSeenTime > 0 || strings.TrimSpace(desc.LastSeenUserAgent) != "" {
		out["seen"] = map[string]any{
			"when": func() any {
				if desc.LastSeenTime > 0 {
					return time.UnixMilli(desc.LastSeenTime).UTC()
				}
				return nil
			}(),
			"ua": strings.TrimSpace(desc.LastSeenUserAgent),
		}
	}

	return out
}

func topicSubToMap(sub *pbx.TopicSub) map[string]any {
	if sub == nil {
		return nil
	}
	out := map[string]any{
		"online": sub.Online,
	}
	if sub.UpdatedAt > 0 {
		out["updated"] = time.UnixMilli(sub.UpdatedAt).UTC()
	}
	if sub.DeletedAt > 0 {
		out["deleted"] = time.UnixMilli(sub.DeletedAt).UTC()
	}

	if sub.Acs != nil {
		want := strings.TrimSpace(sub.Acs.Want)
		given := strings.TrimSpace(sub.Acs.Given)
		out["acs"] = map[string]any{
			"want":  want,
			"given": given,
			"mode":  tinodeModeAnd(want, given),
		}
	}
	if sub.ReadId != 0 {
		out["read"] = int(sub.ReadId)
	}
	if sub.RecvId != 0 {
		out["recv"] = int(sub.RecvId)
	}
	if v := jsonFromBytes(sub.Public); v != nil {
		out["public"] = v
	}
	if v := jsonFromBytes(sub.Trusted); v != nil {
		out["trusted"] = v
	}
	if v := jsonFromBytes(sub.Private); v != nil {
		out["private"] = v
	}
	if strings.TrimSpace(sub.UserId) != "" {
		out["user"] = strings.TrimSpace(sub.UserId)
	}
	if strings.TrimSpace(sub.Topic) != "" {
		out["topic"] = strings.TrimSpace(sub.Topic)
	}
	if sub.TouchedAt > 0 {
		out["touched"] = time.UnixMilli(sub.TouchedAt).UTC()
	}
	if sub.SeqId != 0 {
		out["seq"] = int(sub.SeqId)
	}
	if sub.DelId != 0 {
		out["clear"] = int(sub.DelId)
	}
	if sub.LastSeenTime > 0 || strings.TrimSpace(sub.LastSeenUserAgent) != "" {
		out["seen"] = map[string]any{
			"when": func() any {
				if sub.LastSeenTime > 0 {
					return time.UnixMilli(sub.LastSeenTime).UTC()
				}
				return nil
			}(),
			"ua": strings.TrimSpace(sub.LastSeenUserAgent),
		}
	}
	return out
}

func metaToTinodeMeta(meta *pbx.ServerMeta) *tinodeMeta {
	if meta == nil {
		return nil
	}
	out := &tinodeMeta{
		Id:    strings.TrimSpace(meta.Id),
		Topic: strings.TrimSpace(meta.Topic),
	}
	out.Desc = topicDescToMap(meta.Desc)
	if len(meta.Sub) > 0 {
		out.Sub = make([]map[string]any, 0, len(meta.Sub))
		for _, s := range meta.Sub {
			if m := topicSubToMap(s); m != nil {
				out.Sub = append(out.Sub, m)
			}
		}
	}
	return out
}

func ctrlToTinodeCtrl(ctrl *pbx.ServerCtrl) *tinodeCtrl {
	if ctrl == nil {
		return nil
	}
	return &tinodeCtrl{
		Id:     strings.TrimSpace(ctrl.Id),
		Topic:  strings.TrimSpace(ctrl.Topic),
		Code:   int(ctrl.Code),
		Text:   strings.TrimSpace(ctrl.Text),
		Params: decodeByteMap(ctrl.Params),
	}
}

func (c *tinodeGRPCClient) waitCtrl(ctx context.Context, wantID string, timeout time.Duration) (*tinodeCtrl, error) {
	wantID = strings.TrimSpace(wantID)
	deadline := time.NewTimer(timeout)
	defer deadline.Stop()

	for {
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-deadline.C:
			return nil, fmt.Errorf("timed out waiting for tinode ctrl (id=%q)", wantID)
		case msg, ok := <-c.recvCh:
			if !ok {
				if errAny := c.fatalErr.Load(); errAny != nil {
					return nil, errAny.(error)
				}
				return nil, errors.New("tinode grpc stream closed")
			}
			if ctrl := msg.GetCtrl(); ctrl != nil {
				out := ctrlToTinodeCtrl(ctrl)
				if wantID == "" || out.Id == wantID {
					return out, nil
				}
			}
		}
	}
}

func (c *tinodeGRPCClient) waitMetaOrCtrl(ctx context.Context, wantID string, timeout time.Duration) (*tinodeMeta, *tinodeCtrl, error) {
	wantID = strings.TrimSpace(wantID)
	deadline := time.NewTimer(timeout)
	defer deadline.Stop()

	for {
		select {
		case <-ctx.Done():
			return nil, nil, ctx.Err()
		case <-deadline.C:
			return nil, nil, fmt.Errorf("timed out waiting for tinode meta/ctrl (id=%q)", wantID)
		case msg, ok := <-c.recvCh:
			if !ok {
				if errAny := c.fatalErr.Load(); errAny != nil {
					return nil, nil, errAny.(error)
				}
				return nil, nil, errors.New("tinode grpc stream closed")
			}

			if meta := msg.GetMeta(); meta != nil {
				out := metaToTinodeMeta(meta)
				if wantID == "" || out.Id == wantID {
					return out, nil, nil
				}
			}
			if ctrl := msg.GetCtrl(); ctrl != nil {
				out := ctrlToTinodeCtrl(ctrl)
				if wantID == "" || out.Id == wantID {
					return nil, out, nil
				}
			}
		}
	}
}

func buildSetDesc(desc map[string]any) *pbx.SetDesc {
	if len(desc) == 0 {
		return nil
	}
	out := &pbx.SetDesc{}

	if defacs, ok := desc["defacs"].(map[string]any); ok && defacs != nil {
		auth, _ := defacs["auth"].(string)
		anon, _ := defacs["anon"].(string)
		out.DefaultAcs = &pbx.DefaultAcsMode{Auth: strings.TrimSpace(auth), Anon: strings.TrimSpace(anon)}
	}

	if v, ok := desc["public"]; ok && v != nil {
		out.Public = jsonBytes(v)
	}
	if v, ok := desc["private"]; ok && v != nil {
		out.Private = jsonBytes(v)
	}
	if v, ok := desc["trusted"]; ok && v != nil {
		out.Trusted = jsonBytes(v)
	}

	// Empty SetDesc is useless.
	if out.DefaultAcs == nil && len(out.Public) == 0 && len(out.Private) == 0 && len(out.Trusted) == 0 {
		return nil
	}
	return out
}

func buildSetQuery(set map[string]any) *pbx.SetQuery {
	if len(set) == 0 {
		return nil
	}
	out := &pbx.SetQuery{}

	if rawDesc, ok := set["desc"].(map[string]any); ok && rawDesc != nil {
		out.Desc = buildSetDesc(rawDesc)
	}

	if rawTags, ok := set["tags"]; ok && rawTags != nil {
		switch v := rawTags.(type) {
		case []string:
			out.Tags = v
		case []any:
			var tags []string
			for _, it := range v {
				if s, _ := it.(string); strings.TrimSpace(s) != "" {
					tags = append(tags, strings.TrimSpace(s))
				}
			}
			out.Tags = tags
		}
	}

	// Drop empty.
	if out.Desc == nil && len(out.Tags) == 0 && out.Sub == nil && out.Cred == nil && len(out.Aux) == 0 {
		return nil
	}
	return out
}

func (c *tinodeGRPCClient) hi(ctx context.Context, userAgent string) (*tinodeCtrl, error) {
	id := c.nextID()
	pkt := &pbx.ClientMsg{
		Message: &pbx.ClientMsg_Hi{
			Hi: &pbx.ClientHi{
				Id:         id,
				UserAgent:  userAgent,
				Ver:        "0.25",
				Lang:       "EN",
				Background: true,
			},
		},
	}
	if err := c.send(pkt); err != nil {
		return nil, err
	}
	return c.waitCtrl(ctx, id, 10*time.Second)
}

func (c *tinodeGRPCClient) login(ctx context.Context, scheme string, secret []byte) (*tinodeCtrl, error) {
	id := c.nextID()
	pkt := &pbx.ClientMsg{
		Message: &pbx.ClientMsg_Login{
			Login: &pbx.ClientLogin{
				Id:     id,
				Scheme: scheme,
				Secret: secret,
			},
		},
	}
	if err := c.send(pkt); err != nil {
		return nil, err
	}
	return c.waitCtrl(ctx, id, 15*time.Second)
}

func (c *tinodeGRPCClient) sub(ctx context.Context, topic string, set map[string]any) (*tinodeCtrl, error) {
	id := c.nextID()
	pkt := &pbx.ClientMsg{
		Message: &pbx.ClientMsg_Sub{
			Sub: &pbx.ClientSub{
				Id:       id,
				Topic:    topic,
				SetQuery: buildSetQuery(set),
			},
		},
	}
	if err := c.send(pkt); err != nil {
		return nil, err
	}
	return c.waitCtrl(ctx, id, 20*time.Second)
}

func (c *tinodeGRPCClient) setSubGiven(ctx context.Context, topic, userID, mode string) (*tinodeCtrl, error) {
	id := c.nextID()
	pkt := &pbx.ClientMsg{
		Message: &pbx.ClientMsg_Set{
			Set: &pbx.ClientSet{
				Id:    id,
				Topic: topic,
				Query: &pbx.SetQuery{
					Sub: &pbx.SetSub{
						UserId: userID,
						Mode:   mode,
					},
				},
			},
		},
	}
	if err := c.send(pkt); err != nil {
		return nil, err
	}
	return c.waitCtrl(ctx, id, 20*time.Second)
}

func (c *tinodeGRPCClient) setDesc(ctx context.Context, topic string, desc map[string]any) (*tinodeCtrl, error) {
	id := c.nextID()
	pkt := &pbx.ClientMsg{
		Message: &pbx.ClientMsg_Set{
			Set: &pbx.ClientSet{
				Id:    id,
				Topic: topic,
				Query: &pbx.SetQuery{Desc: buildSetDesc(desc)},
			},
		},
	}
	if err := c.send(pkt); err != nil {
		return nil, err
	}
	return c.waitCtrl(ctx, id, 20*time.Second)
}

func (c *tinodeGRPCClient) delSub(ctx context.Context, topic, userID string) (*tinodeCtrl, error) {
	id := c.nextID()
	pkt := &pbx.ClientMsg{
		Message: &pbx.ClientMsg_Del{
			Del: &pbx.ClientDel{
				Id:     id,
				Topic:  topic,
				What:   pbx.ClientDel_SUB,
				UserId: userID,
			},
		},
	}
	if err := c.send(pkt); err != nil {
		return nil, err
	}
	return c.waitCtrl(ctx, id, 20*time.Second)
}

func (c *tinodeGRPCClient) delTopic(ctx context.Context, topic string) (*tinodeCtrl, error) {
	id := c.nextID()
	pkt := &pbx.ClientMsg{
		Message: &pbx.ClientMsg_Del{
			Del: &pbx.ClientDel{
				Id:    id,
				Topic: topic,
				What:  pbx.ClientDel_TOPIC,
			},
		},
	}
	if err := c.send(pkt); err != nil {
		return nil, err
	}
	return c.waitCtrl(ctx, id, 20*time.Second)
}

func (c *tinodeGRPCClient) setAccountState(ctx context.Context, userID, state string) (*tinodeCtrl, error) {
	id := c.nextID()
	pkt := &pbx.ClientMsg{
		Message: &pbx.ClientMsg_Acc{
			Acc: &pbx.ClientAcc{
				Id:     id,
				UserId: userID,
				State:  state,
			},
		},
	}
	if err := c.send(pkt); err != nil {
		return nil, err
	}
	return c.waitCtrl(ctx, id, 20*time.Second)
}

func (c *tinodeGRPCClient) pub(ctx context.Context, topic string, content any, head map[string]any, noEcho bool, asUser string) (*tinodeCtrl, error) {
	id := c.nextID()
	headBytes := map[string][]byte{}
	for k, v := range head {
		if v == nil {
			continue
		}
		headBytes[k] = jsonBytes(v)
	}

	pkt := &pbx.ClientMsg{
		Message: &pbx.ClientMsg_Pub{
			Pub: &pbx.ClientPub{
				Id:      id,
				Topic:   topic,
				NoEcho:  noEcho,
				Head:    headBytes,
				Content: jsonBytes(content),
			},
		},
	}

	if strings.TrimSpace(asUser) != "" {
		pkt.Extra = &pbx.ClientExtra{
			OnBehalfOf: strings.TrimSpace(asUser),
			// Make the effective auth level explicit. This matches existing longpoll behavior.
			AuthLevel: pbx.AuthLevel_AUTH,
		}
	}

	if err := c.send(pkt); err != nil {
		return nil, err
	}
	return c.waitCtrl(ctx, id, 20*time.Second)
}

func (c *tinodeGRPCClient) getDesc(ctx context.Context, topic, asUser, asAuthLevel string) (*tinodeMeta, *tinodeCtrl, error) {
	id := c.nextID()
	pkt := &pbx.ClientMsg{
		Message: &pbx.ClientMsg_Get{
			Get: &pbx.ClientGet{
				Id:    id,
				Topic: topic,
				Query: &pbx.GetQuery{What: "desc"},
			},
		},
	}
	if strings.TrimSpace(asUser) != "" || strings.TrimSpace(asAuthLevel) != "" {
		pkt.Extra = &pbx.ClientExtra{
			OnBehalfOf: strings.TrimSpace(asUser),
			AuthLevel:  parseAuthLevelString(asAuthLevel),
		}
	}

	if err := c.send(pkt); err != nil {
		return nil, nil, err
	}
	return c.waitMetaOrCtrl(ctx, id, 20*time.Second)
}

func (c *tinodeGRPCClient) getSubs(ctx context.Context, topic string, limit int) ([]map[string]any, error) {
	id := c.nextID()
	opts := &pbx.GetOpts{}
	if limit > 0 {
		opts.Limit = int32(limit)
	}

	pkt := &pbx.ClientMsg{
		Message: &pbx.ClientMsg_Get{
			Get: &pbx.ClientGet{
				Id:    id,
				Topic: topic,
				Query: &pbx.GetQuery{
					What: "sub",
					Sub:  opts,
				},
			},
		},
	}
	if err := c.send(pkt); err != nil {
		return nil, err
	}

	meta, ctrl, err := c.waitMetaOrCtrl(ctx, id, 20*time.Second)
	if err != nil {
		return nil, err
	}
	if ctrl != nil {
		if ctrl.Code == 204 {
			return nil, nil
		}
		if ctrl.Code >= 200 && ctrl.Code < 300 {
			return nil, nil
		}
		return nil, fmt.Errorf("tinode get.sub failed: code=%d text=%q", ctrl.Code, ctrl.Text)
	}
	if meta == nil {
		return nil, nil
	}
	return meta.Sub, nil
}
