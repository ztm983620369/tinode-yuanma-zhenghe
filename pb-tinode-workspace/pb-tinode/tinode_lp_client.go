package main

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"
)

type tinodeCtrl struct {
	Id        string         `json:"id,omitempty"`
	Topic     string         `json:"topic,omitempty"`
	Code      int            `json:"code,omitempty"`
	Text      string         `json:"text,omitempty"`
	Params    map[string]any `json:"params,omitempty"`
	Timestamp string         `json:"ts,omitempty"`
}

type tinodeMeta struct {
	Id        string           `json:"id,omitempty"`
	Topic     string           `json:"topic,omitempty"`
	Timestamp string           `json:"ts,omitempty"`
	Desc      map[string]any   `json:"desc,omitempty"`
	Sub       []map[string]any `json:"sub,omitempty"`
}

type tinodeServerMsg struct {
	Ctrl *tinodeCtrl `json:"ctrl,omitempty"`
	Meta *tinodeMeta `json:"meta,omitempty"`
	// Other fields are ignored for this client.
}

type tinodeLPClient struct {
	baseURL    *url.URL
	apiKey     string
	sid        string
	httpClient *http.Client
	nextMsgID  int
}

func newTinodeLPClient(tinodePublicURL, apiKey string) (*tinodeLPClient, error) {
	tinodePublicURL = strings.TrimSpace(tinodePublicURL)
	apiKey = strings.TrimSpace(apiKey)
	if tinodePublicURL == "" {
		return nil, errors.New("tinode public url is required")
	}
	if apiKey == "" {
		return nil, errors.New("tinode api key is required")
	}

	base, err := url.Parse(tinodePublicURL)
	if err != nil {
		return nil, fmt.Errorf("invalid tinode public url: %w", err)
	}
	if base.Scheme != "http" && base.Scheme != "https" {
		return nil, fmt.Errorf("unsupported tinode public url scheme %q (expected http/https)", base.Scheme)
	}
	if base.Host == "" {
		return nil, errors.New("tinode public url host is empty")
	}

	return &tinodeLPClient{
		baseURL: base,
		apiKey:  apiKey,
		httpClient: &http.Client{
			Timeout: 15 * time.Second,
		},
	}, nil
}

func (c *tinodeLPClient) nextID() string {
	c.nextMsgID++
	return fmt.Sprintf("%d", c.nextMsgID)
}

func (c *tinodeLPClient) endpointURL(includeSid bool) string {
	u := *c.baseURL
	u.Path = strings.TrimRight(u.Path, "/") + "/v0/channels/lp"

	q := u.Query()
	q.Set("apikey", c.apiKey)
	if includeSid {
		q.Set("sid", c.sid)
	}
	u.RawQuery = q.Encode()
	return u.String()
}

func (c *tinodeLPClient) open(ctx context.Context) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.endpointURL(false), nil)
	if err != nil {
		return err
	}

	resp, err := c.httpClient.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()

	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		respBody, _ := io.ReadAll(resp.Body)
		return fmt.Errorf("tinode open failed: http %d: %s", resp.StatusCode, strings.TrimSpace(string(respBody)))
	}

	body, err := io.ReadAll(resp.Body)
	if err != nil {
		return err
	}

	msgs, err := parseTinodeServerMsgs(body)
	if err != nil {
		return err
	}
	for _, msg := range msgs {
		if msg.Ctrl == nil {
			continue
		}
		sid, _ := msg.Ctrl.Params["sid"].(string)
		sid = strings.TrimSpace(sid)
		if sid != "" {
			c.sid = sid
			return nil
		}
	}

	return errors.New("tinode longpoll did not return a session id")
}

func (c *tinodeLPClient) send(ctx context.Context, packet any) error {
	if strings.TrimSpace(c.sid) == "" {
		return errors.New("tinode session is not open (missing sid)")
	}

	body, err := json.Marshal(packet)
	if err != nil {
		return err
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.endpointURL(true), bytes.NewReader(body))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")

	resp, err := c.httpClient.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()

	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		respBody, _ := io.ReadAll(resp.Body)
		return fmt.Errorf("tinode send failed: http %d: %s", resp.StatusCode, strings.TrimSpace(string(respBody)))
	}
	return nil
}

func (c *tinodeLPClient) recv(ctx context.Context) ([]tinodeServerMsg, error) {
	if strings.TrimSpace(c.sid) == "" {
		return nil, errors.New("tinode session is not open (missing sid)")
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.endpointURL(true), nil)
	if err != nil {
		return nil, err
	}

	resp, err := c.httpClient.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()

	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		respBody, _ := io.ReadAll(resp.Body)
		return nil, fmt.Errorf("tinode recv failed: http %d: %s", resp.StatusCode, strings.TrimSpace(string(respBody)))
	}

	body, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, err
	}
	return parseTinodeServerMsgs(body)
}

func (c *tinodeLPClient) waitCtrl(ctx context.Context, wantID string, timeout time.Duration) (*tinodeCtrl, error) {
	wantID = strings.TrimSpace(wantID)

	deadline := time.NewTimer(timeout)
	defer deadline.Stop()

	for {
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-deadline.C:
			return nil, fmt.Errorf("timed out waiting for tinode ctrl (id=%q)", wantID)
		default:
		}

		msgs, err := c.recv(ctx)
		if err != nil {
			return nil, err
		}
		if len(msgs) == 0 {
			time.Sleep(200 * time.Millisecond)
			continue
		}
		for _, msg := range msgs {
			if msg.Ctrl == nil {
				continue
			}
			if wantID == "" || msg.Ctrl.Id == wantID {
				return msg.Ctrl, nil
			}
		}
	}
}

func (c *tinodeLPClient) waitMeta(ctx context.Context, wantID string, timeout time.Duration) (*tinodeMeta, error) {
	wantID = strings.TrimSpace(wantID)

	deadline := time.NewTimer(timeout)
	defer deadline.Stop()

	for {
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-deadline.C:
			return nil, fmt.Errorf("timed out waiting for tinode meta (id=%q)", wantID)
		default:
		}

		msgs, err := c.recv(ctx)
		if err != nil {
			return nil, err
		}
		if len(msgs) == 0 {
			time.Sleep(200 * time.Millisecond)
			continue
		}
		for _, msg := range msgs {
			if msg.Meta == nil {
				continue
			}
			if wantID == "" || msg.Meta.Id == wantID {
				return msg.Meta, nil
			}
		}
	}
}

func (c *tinodeLPClient) waitMetaOrCtrl(ctx context.Context, wantID string, timeout time.Duration) (*tinodeMeta, *tinodeCtrl, error) {
	wantID = strings.TrimSpace(wantID)

	deadline := time.NewTimer(timeout)
	defer deadline.Stop()

	for {
		select {
		case <-ctx.Done():
			return nil, nil, ctx.Err()
		case <-deadline.C:
			return nil, nil, fmt.Errorf("timed out waiting for tinode meta/ctrl (id=%q)", wantID)
		default:
		}

		msgs, err := c.recv(ctx)
		if err != nil {
			return nil, nil, err
		}
		if len(msgs) == 0 {
			time.Sleep(200 * time.Millisecond)
			continue
		}
		for _, msg := range msgs {
			if msg.Meta != nil && (wantID == "" || msg.Meta.Id == wantID) {
				return msg.Meta, nil, nil
			}
			if msg.Ctrl != nil && (wantID == "" || msg.Ctrl.Id == wantID) {
				return nil, msg.Ctrl, nil
			}
		}
	}
}

func (c *tinodeLPClient) hi(ctx context.Context, userAgent string) (*tinodeCtrl, error) {
	id := c.nextID()
	pkt := map[string]any{
		"hi": map[string]any{
			"id":   id,
			"ver":  "0.25",
			"ua":   userAgent,
			"lang": "EN",
			"bkg":  true,
		},
	}

	if err := c.send(ctx, pkt); err != nil {
		return nil, err
	}
	return c.waitCtrl(ctx, id, 10*time.Second)
}

func (c *tinodeLPClient) login(ctx context.Context, scheme string, secret []byte) (*tinodeCtrl, error) {
	id := c.nextID()
	pkt := map[string]any{
		"login": map[string]any{
			"id":     id,
			"scheme": scheme,
			// Tinode's JSON protocol expects bytes as base64-encoded strings.
			"secret": base64.StdEncoding.EncodeToString(secret),
		},
	}

	if err := c.send(ctx, pkt); err != nil {
		return nil, err
	}
	return c.waitCtrl(ctx, id, 15*time.Second)
}

func (c *tinodeLPClient) sub(ctx context.Context, topic string, set map[string]any) (*tinodeCtrl, error) {
	id := c.nextID()
	sub := map[string]any{
		"id":    id,
		"topic": topic,
		"bkg":   true,
	}
	if len(set) > 0 {
		sub["set"] = set
	}

	pkt := map[string]any{"sub": sub}
	if err := c.send(ctx, pkt); err != nil {
		return nil, err
	}
	return c.waitCtrl(ctx, id, 20*time.Second)
}

func (c *tinodeLPClient) setSubGiven(ctx context.Context, topic, userID, mode string) (*tinodeCtrl, error) {
	id := c.nextID()
	pkt := map[string]any{
		"set": map[string]any{
			"id":    id,
			"topic": topic,
			"sub": map[string]any{
				"user": userID,
				"mode": mode,
			},
		},
	}

	if err := c.send(ctx, pkt); err != nil {
		return nil, err
	}
	return c.waitCtrl(ctx, id, 20*time.Second)
}

func (c *tinodeLPClient) setDesc(ctx context.Context, topic string, desc map[string]any) (*tinodeCtrl, error) {
	id := c.nextID()
	pkt := map[string]any{
		"set": map[string]any{
			"id":    id,
			"topic": topic,
			"desc":  desc,
		},
	}

	if err := c.send(ctx, pkt); err != nil {
		return nil, err
	}
	return c.waitCtrl(ctx, id, 20*time.Second)
}

func (c *tinodeLPClient) delSub(ctx context.Context, topic, userID string) (*tinodeCtrl, error) {
	id := c.nextID()
	pkt := map[string]any{
		"del": map[string]any{
			"id":    id,
			"topic": topic,
			"what":  "sub",
			"user":  userID,
		},
	}

	if err := c.send(ctx, pkt); err != nil {
		return nil, err
	}
	return c.waitCtrl(ctx, id, 20*time.Second)
}

func (c *tinodeLPClient) delTopic(ctx context.Context, topic string) (*tinodeCtrl, error) {
	id := c.nextID()
	pkt := map[string]any{
		"del": map[string]any{
			"id":    id,
			"topic": topic,
			"what":  "topic",
		},
	}

	if err := c.send(ctx, pkt); err != nil {
		return nil, err
	}
	return c.waitCtrl(ctx, id, 20*time.Second)
}

func (c *tinodeLPClient) setAccountState(ctx context.Context, userID, state string) (*tinodeCtrl, error) {
	id := c.nextID()
	pkt := map[string]any{
		"acc": map[string]any{
			"id":     id,
			"user":   userID,
			"status": state,
		},
	}

	if err := c.send(ctx, pkt); err != nil {
		return nil, err
	}
	return c.waitCtrl(ctx, id, 20*time.Second)
}

func (c *tinodeLPClient) pub(ctx context.Context, topic string, content any, head map[string]any, noEcho bool, asUser string) (*tinodeCtrl, error) {
	id := c.nextID()

	pub := map[string]any{
		"id":      id,
		"topic":   topic,
		"noecho":  noEcho,
		"content": content,
	}
	if len(head) > 0 {
		pub["head"] = head
	}

	pkt := map[string]any{
		"pub": pub,
	}
	if strings.TrimSpace(asUser) != "" {
		pkt["extra"] = map[string]any{
			"obo": asUser,
		}
	}

	if err := c.send(ctx, pkt); err != nil {
		return nil, err
	}
	return c.waitCtrl(ctx, id, 20*time.Second)
}

func (c *tinodeLPClient) getDesc(ctx context.Context, topic, asUser, asAuthLevel string) (*tinodeMeta, *tinodeCtrl, error) {
	id := c.nextID()

	pkt := map[string]any{
		"get": map[string]any{
			"id":    id,
			"topic": topic,
			"what":  "desc",
		},
	}

	extra := map[string]any{}
	if strings.TrimSpace(asUser) != "" {
		extra["obo"] = asUser
	}
	if strings.TrimSpace(asAuthLevel) != "" {
		extra["authlevel"] = asAuthLevel
	}
	if len(extra) > 0 {
		pkt["extra"] = extra
	}

	if err := c.send(ctx, pkt); err != nil {
		return nil, nil, err
	}
	return c.waitMetaOrCtrl(ctx, id, 20*time.Second)
}

func (c *tinodeLPClient) getSubs(ctx context.Context, topic string, limit int) ([]map[string]any, error) {
	id := c.nextID()

	opts := map[string]any{}
	if limit > 0 {
		opts["limit"] = limit
	}

	pkt := map[string]any{
		"get": map[string]any{
			"id":    id,
			"topic": topic,
			"what":  "sub",
			"sub":   opts,
		},
	}

	if err := c.send(ctx, pkt); err != nil {
		return nil, err
	}

	// {get what="sub"} responds with a {meta} packet on success; empty result may be a {ctrl 204}.
	deadline := time.NewTimer(20 * time.Second)
	defer deadline.Stop()
	for {
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-deadline.C:
			return nil, fmt.Errorf("timed out waiting for tinode get.sub (id=%q)", id)
		default:
		}

		msgs, err := c.recv(ctx)
		if err != nil {
			return nil, err
		}
		if len(msgs) == 0 {
			time.Sleep(200 * time.Millisecond)
			continue
		}
		for _, msg := range msgs {
			if msg.Meta != nil && msg.Meta.Id == id {
				return msg.Meta.Sub, nil
			}
			if msg.Ctrl != nil && msg.Ctrl.Id == id {
				if msg.Ctrl.Code == http.StatusNoContent {
					return nil, nil
				}
				if msg.Ctrl.Code >= 200 && msg.Ctrl.Code < 300 {
					return nil, nil
				}
				return nil, fmt.Errorf("tinode get.sub failed: code=%d text=%q", msg.Ctrl.Code, msg.Ctrl.Text)
			}
		}
	}
}

func (c *tinodeLPClient) Close() error { return nil }

func parseTinodeServerMsgs(body []byte) ([]tinodeServerMsg, error) {
	trimmed := bytes.TrimSpace(body)
	if len(trimmed) == 0 {
		return nil, nil
	}

	var one tinodeServerMsg
	if err := json.Unmarshal(trimmed, &one); err == nil {
		return []tinodeServerMsg{one}, nil
	}

	var many []tinodeServerMsg
	if err := json.Unmarshal(trimmed, &many); err == nil {
		return many, nil
	}

	return nil, fmt.Errorf("invalid tinode longpoll json response: %s", strings.TrimSpace(string(trimmed)))
}
