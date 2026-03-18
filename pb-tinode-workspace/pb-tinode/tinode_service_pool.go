package main

import (
	"context"
	"net/http"
	"os"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/pocketbase/pocketbase/core"
)

type tinodeServiceClient struct {
	client tinodeClient
	pool   *tinodeServicePool
	bad    bool
}

func (c *tinodeServiceClient) Release() {
	if c == nil || c.pool == nil || c.client == nil {
		return
	}
	if c.bad {
		c.pool.discard(c.client)
		return
	}
	c.pool.release(c.client)
}

func (c *tinodeServiceClient) mark(err error, ctrl *tinodeCtrl) {
	if err != nil {
		c.bad = true
		return
	}
	if ctrl != nil && (ctrl.Code == http.StatusForbidden || ctrl.Code == http.StatusUnauthorized) {
		c.bad = true
	}
}

func (c *tinodeServiceClient) sub(ctx context.Context, topic string, set map[string]any) (*tinodeCtrl, error) {
	ctrl, err := c.client.sub(ctx, topic, set)
	c.mark(err, ctrl)
	return ctrl, err
}

func (c *tinodeServiceClient) setDesc(ctx context.Context, topic string, desc map[string]any) (*tinodeCtrl, error) {
	ctrl, err := c.client.setDesc(ctx, topic, desc)
	c.mark(err, ctrl)
	return ctrl, err
}

func (c *tinodeServiceClient) delTopic(ctx context.Context, topic string) (*tinodeCtrl, error) {
	ctrl, err := c.client.delTopic(ctx, topic)
	c.mark(err, ctrl)
	return ctrl, err
}

func (c *tinodeServiceClient) setSubGiven(ctx context.Context, topic, userID, mode string) (*tinodeCtrl, error) {
	ctrl, err := c.client.setSubGiven(ctx, topic, userID, mode)
	c.mark(err, ctrl)
	return ctrl, err
}

func (c *tinodeServiceClient) delSub(ctx context.Context, topic, userID string) (*tinodeCtrl, error) {
	ctrl, err := c.client.delSub(ctx, topic, userID)
	c.mark(err, ctrl)
	return ctrl, err
}

func (c *tinodeServiceClient) setAccountState(ctx context.Context, userID, state string) (*tinodeCtrl, error) {
	ctrl, err := c.client.setAccountState(ctx, userID, state)
	c.mark(err, ctrl)
	return ctrl, err
}

func (c *tinodeServiceClient) pub(ctx context.Context, topic string, content any, head map[string]any, noEcho bool, asUser string) (*tinodeCtrl, error) {
	ctrl, err := c.client.pub(ctx, topic, content, head, noEcho, asUser)
	c.mark(err, ctrl)
	return ctrl, err
}

func (c *tinodeServiceClient) getDesc(ctx context.Context, topic, asUser, asAuthLevel string) (*tinodeMeta, *tinodeCtrl, error) {
	meta, ctrl, err := c.client.getDesc(ctx, topic, asUser, asAuthLevel)
	c.mark(err, ctrl)
	return meta, ctrl, err
}

func (c *tinodeServiceClient) getSubs(ctx context.Context, topic string, limit int) ([]map[string]any, error) {
	subs, err := c.client.getSubs(ctx, topic, limit)
	if err != nil {
		c.bad = true
	}
	return subs, err
}

type tinodeServicePool struct {
	mu    sync.Mutex
	idle  []tinodeClient
	total int
	max   int
}

var globalTinodeServicePool = &tinodeServicePool{
	max: getTinodeServicePoolSize(),
}

func getTinodeServicePoolSize() int {
	raw := strings.TrimSpace(os.Getenv("TINODE_SERVICE_POOL_SIZE"))
	if raw == "" {
		return 6
	}
	value, err := strconv.Atoi(raw)
	if err != nil || value <= 0 {
		return 6
	}
	if value > 32 {
		return 32
	}
	return value
}

func (p *tinodeServicePool) acquire(ctx context.Context, app core.App) (tinodeClient, error) {
	for {
		p.mu.Lock()
		idleCount := len(p.idle)
		if idleCount > 0 {
			client := p.idle[idleCount-1]
			p.idle = p.idle[:idleCount-1]
			p.mu.Unlock()
			return client, nil
		}
		if p.total < p.max {
			p.total++
			p.mu.Unlock()

			client, err := newAuthenticatedTinodeServiceClient(ctx, app)
			if err != nil {
				p.mu.Lock()
				p.total--
				p.mu.Unlock()
				return nil, err
			}
			return client, nil
		}
		p.mu.Unlock()

		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-time.After(10 * time.Millisecond):
		}
	}
}

func (p *tinodeServicePool) release(client tinodeClient) {
	if client == nil {
		return
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	p.idle = append(p.idle, client)
}

func (p *tinodeServicePool) discard(client tinodeClient) {
	if client == nil {
		return
	}

	// Close the underlying transport session outside of the pool lock.
	_ = client.Close()

	p.mu.Lock()
	if p.total > 0 {
		p.total--
	}
	p.mu.Unlock()
}
