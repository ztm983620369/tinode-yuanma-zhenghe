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
	"os"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

type config struct {
	PBBase        string
	TinodeBase    string
	TinodeAPIKey  string
	SuperuserMail string
	SuperuserPass string
	UserPass      string
	Prefix        string

	UserCount          int
	TopicCount         int
	MessagePerTopic    int
	ScenarioConcurrency int
}

type pbAuthResponse struct {
	Token  string `json:"token"`
	Record struct {
		ID string `json:"id"`
	} `json:"record"`
}

type pbListResponse[T any] struct {
	Items []T `json:"items"`
}

type userRecord struct {
	ID    string `json:"id"`
	Email string `json:"email"`
}

type topicRecord struct {
	ID      string `json:"id"`
	TopicID string `json:"topic_id"`
	Name    string `json:"name"`
	Owner   string `json:"owner"`
}

type lpCtrl struct {
	Ctrl struct {
		Code   int            `json:"code"`
		Text   string         `json:"text"`
		Params map[string]any `json:"params"`
	} `json:"ctrl"`
}

type lpData struct {
	Data struct {
		Topic string `json:"topic"`
		Seq   int    `json:"seq"`
	} `json:"data"`
}

type harness struct {
	cfg    config
	client *http.Client
	token  string

	mu     sync.Mutex
	users  []userRecord
	topics []topicRecord
}

type phaseResult struct {
	Name      string
	Total     int
	Success   int
	Failures  int
	P50       time.Duration
	P95       time.Duration
	P99       time.Duration
	Max       time.Duration
	Examples  []string
}

type timedError struct {
	Duration time.Duration
	Err      error
}

func main() {
	cfg := config{
		PBBase:        getenv("PB_LOAD_BASE", "http://127.0.0.1:8090"),
		TinodeBase:    getenv("TINODE_LOAD_BASE", "http://127.0.0.1:6060"),
		TinodeAPIKey:  getenv("TINODE_LOAD_API_KEY", "AQEAAAABAAD_rAp4DJh05a1HAwFT3A6K"),
		SuperuserMail: getenv("PB_LOAD_SU_EMAIL", "admin@example.com"),
		SuperuserPass: getenv("PB_LOAD_SU_PASS", "AdminPass1234567890"),
		UserPass:      getenv("PB_LOAD_USER_PASS", "LoadUserPass123456"),
		Prefix:        fmt.Sprintf("load-%d", time.Now().Unix()),

		UserCount:           12,
		TopicCount:          8,
		MessagePerTopic:     5,
		ScenarioConcurrency: 4,
	}

	h := &harness{
		cfg: cfg,
		client: &http.Client{
			Timeout: 20 * time.Second,
		},
	}

	ctx := context.Background()
	if err := h.authSuperuser(ctx); err != nil {
		fatalf("superuser auth failed: %v", err)
	}

	results := make([]phaseResult, 0, 10)

	usersPhase := h.runPhase("users/create", cfg.UserCount, cfg.ScenarioConcurrency, func(i int) error {
		email := fmt.Sprintf("%s-user-%02d@example.com", cfg.Prefix, i)
		name := fmt.Sprintf("Load User %02d", i)
		user, err := h.createUser(ctx, email, name)
		if err == nil {
			h.mu.Lock()
			h.users = append(h.users, user)
			h.mu.Unlock()
		}
		return err
	})
	results = append(results, usersPhase)

	sessionUser, sessionPBToken, sessionTinodeUser, sessionSID, err := h.openTinodeSession(ctx, h.users[0].Email, cfg.UserPass)
	if err != nil {
		fatalf("tinode live session open failed: %v", err)
	}

	topicsPhase := h.runPhase("topics/create", cfg.TopicCount, cfg.ScenarioConcurrency, func(i int) error {
		owner := h.users[i%len(h.users)].ID
		name := fmt.Sprintf("%s-topic-%02d", cfg.Prefix, i)
		topic, err := h.createTopic(ctx, name, owner)
		if err == nil {
			h.mu.Lock()
			h.topics = append(h.topics, topic)
			h.mu.Unlock()
		}
		return err
	})
	results = append(results, topicsPhase)

	patchPhase := h.runPhase("topics/patch", len(h.topics), cfg.ScenarioConcurrency, func(i int) error {
		topic := h.topics[i]
		body := map[string]any{
			"items": []map[string]any{
				{
					"topic_ref":   topic.ID,
					"name":        topic.Name + "-patched",
					"defacs":      "JR",
					"public_info": map[string]any{"announcement": "load patched"},
				},
			},
		}
		return h.postJSON(ctx, "/api/tinode/topics/patch", body, nil)
	})
	results = append(results, patchPhase)

	memberBatchPhase := h.runPhase("members/batch", len(h.topics), cfg.ScenarioConcurrency, func(i int) error {
		topic := h.topics[i]
		userA := h.users[(i+1)%len(h.users)].ID
		userB := h.users[(i+2)%len(h.users)].ID
		body := map[string]any{
			"items": []map[string]any{
				{"pb_record_id": topic.Owner, "role": "owner"},
				{"pb_record_id": userA, "role": "member"},
				{"pb_record_id": userB, "role": "readonly"},
			},
		}
		return h.postJSON(ctx, fmt.Sprintf("/api/tinode/topics/%s/members/batch", topic.ID), body, nil)
	})
	results = append(results, memberBatchPhase)

	memberSyncPhase := h.runPhase("members/sync", len(h.topics), cfg.ScenarioConcurrency, func(i int) error {
		topic := h.topics[i]
		userA := h.users[(i+3)%len(h.users)].ID
		body := map[string]any{
			"items": []map[string]any{
				{"pb_record_id": topic.Owner, "role": "owner"},
				{"pb_record_id": userA, "role": "readonly"},
			},
			"prune_missing": true,
		}
		return h.postJSON(ctx, fmt.Sprintf("/api/tinode/topics/%s/members/sync", topic.ID), body, nil)
	})
	results = append(results, memberSyncPhase)

	messageTasks := len(h.topics) * cfg.MessagePerTopic
	messagesPhase := h.runPhase("messages/create", messageTasks, cfg.ScenarioConcurrency*2, func(i int) error {
		topic := h.topics[i%len(h.topics)]
		body := map[string]any{
			"topic":   topic.ID,
			"content": map[string]any{"txt": fmt.Sprintf("load message %d", i)},
			"head":    map[string]any{"auto": true},
			"notes":   "load test message",
		}
		return h.postJSON(ctx, "/api/collections/tinode_messages/records", body, nil)
	})
	results = append(results, messagesPhase)

	statePhase := h.runPhase("users/state", 12, cfg.ScenarioConcurrency, func(i int) error {
		user := h.users[1+(i%(len(h.users)-1))]
		state := "susp"
		if i%2 == 1 {
			state = "ok"
		}
		body := map[string]any{
			"desired_state": state,
			"user_ids":      []string{user.ID},
			"notes":         "load state",
		}
		return h.postJSON(ctx, "/api/tinode/users/state", body, nil)
	})
	results = append(results, statePhase)

	kickPhase := h.runPhase("users/kick", 8, cfg.ScenarioConcurrency, func(i int) error {
		user := h.users[1+(i%(len(h.users)-1))]
		body := map[string]any{
			"user_ids": []string{user.ID},
		}
		return h.postJSON(ctx, "/api/tinode/users/kick", body, nil)
	})
	results = append(results, kickPhase)

	kickVerify := verifyKick(ctx, cfg, sessionPBToken, sessionTinodeUser, sessionSID)
	results = append(results, kickVerify)

	stateVerify := verifySuspendAndRelogin(ctx, h, sessionUser.Email)
	results = append(results, stateVerify)

	deletePhase := h.runPhase("topics/delete", len(h.topics), cfg.ScenarioConcurrency, func(i int) error {
		body := map[string]any{
			"topic_refs": []string{h.topics[i].ID},
		}
		return h.postJSON(ctx, "/api/tinode/topics/delete", body, nil)
	})
	results = append(results, deletePhase)

	deleteVerify := h.verifyTopicDeletion(ctx)
	results = append(results, deleteVerify)

	printResults(results)
}

func getenv(key, fallback string) string {
	if value := strings.TrimSpace(os.Getenv(key)); value != "" {
		return value
	}
	return fallback
}

func fatalf(format string, args ...any) {
	fmt.Fprintf(os.Stderr, format+"\n", args...)
	os.Exit(1)
}

func (h *harness) authSuperuser(ctx context.Context) error {
	body := map[string]string{
		"identity": h.cfg.SuperuserMail,
		"password": h.cfg.SuperuserPass,
	}
	var out pbAuthResponse
	if err := h.postJSON(ctx, "/api/collections/_superusers/auth-with-password", body, &out); err != nil {
		return err
	}
	h.token = out.Token
	if h.token == "" {
		return errors.New("empty superuser token")
	}
	return nil
}

func (h *harness) createUser(ctx context.Context, email, name string) (userRecord, error) {
	body := map[string]string{
		"email":           email,
		"password":        h.cfg.UserPass,
		"passwordConfirm": h.cfg.UserPass,
		"name":            name,
	}
	var out userRecord
	err := h.postJSON(ctx, "/api/collections/users/records", body, &out)
	return out, err
}

func (h *harness) createTopic(ctx context.Context, name, owner string) (topicRecord, error) {
	body := map[string]any{
		"kind":   "grp",
		"name":   name,
		"owner":  owner,
		"defacs": "JRWPS",
	}
	var out topicRecord
	err := h.postJSON(ctx, "/api/collections/tinode_topics/records", body, &out)
	return out, err
}

func (h *harness) pbUserAuth(ctx context.Context, email, password string) (pbAuthResponse, error) {
	body := map[string]string{
		"identity": email,
		"password": password,
	}
	var out pbAuthResponse
	err := h.postJSONNoAuth(ctx, "/api/collections/users/auth-with-password", body, &out)
	return out, err
}

func (h *harness) postJSONNoAuth(ctx context.Context, path string, body any, out any) error {
	return h.doJSON(ctx, http.MethodPost, path, "", body, out)
}

func (h *harness) postJSON(ctx context.Context, path string, body any, out any) error {
	return h.doJSON(ctx, http.MethodPost, path, h.token, body, out)
}

func (h *harness) doJSON(ctx context.Context, method, path, token string, body any, out any) error {
	var payload []byte
	var err error
	if body != nil {
		payload, err = json.Marshal(body)
		if err != nil {
			return err
		}
	}

	req, err := http.NewRequestWithContext(ctx, method, strings.TrimRight(h.cfg.PBBase, "/")+path, bytes.NewReader(payload))
	if err != nil {
		return err
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if token != "" {
		req.Header.Set("Authorization", token)
	}

	resp, err := h.client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()

	data, err := io.ReadAll(resp.Body)
	if err != nil {
		return err
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return fmt.Errorf("http %d: %s", resp.StatusCode, strings.TrimSpace(string(data)))
	}
	if out != nil {
		if err := json.Unmarshal(data, out); err != nil {
			return fmt.Errorf("unmarshal response: %w (%s)", err, strings.TrimSpace(string(data)))
		}
	}
	return nil
}

func (h *harness) runPhase(name string, total, concurrency int, fn func(i int) error) phaseResult {
	if total <= 0 {
		return phaseResult{Name: name}
	}
	if concurrency <= 0 {
		concurrency = 1
	}

	start := time.Now()
	var success int64
	results := make([]time.Duration, 0, total)
	errorsSeen := make([]string, 0, 5)
	var mu sync.Mutex

	tasks := make(chan int)
	var wg sync.WaitGroup

	worker := func() {
		defer wg.Done()
		for i := range tasks {
			opStart := time.Now()
			err := fn(i)
			dur := time.Since(opStart)

			mu.Lock()
			results = append(results, dur)
			if err != nil && len(errorsSeen) < 5 {
				errorsSeen = append(errorsSeen, err.Error())
			}
			mu.Unlock()

			if err == nil {
				atomic.AddInt64(&success, 1)
			}
		}
	}

	for i := 0; i < concurrency; i++ {
		wg.Add(1)
		go worker()
	}
	for i := 0; i < total; i++ {
		tasks <- i
	}
	close(tasks)
	wg.Wait()

	sort.Slice(results, func(i, j int) bool { return results[i] < results[j] })

	totalDuration := time.Since(start)
	_ = totalDuration

	return phaseResult{
		Name:     name,
		Total:    total,
		Success:  int(success),
		Failures: total - int(success),
		P50:      percentile(results, 50),
		P95:      percentile(results, 95),
		P99:      percentile(results, 99),
		Max:      percentile(results, 100),
		Examples: errorsSeen,
	}
}

func percentile(values []time.Duration, p int) time.Duration {
	if len(values) == 0 {
		return 0
	}
	if p <= 0 {
		return values[0]
	}
	if p >= 100 {
		return values[len(values)-1]
	}
	index := (len(values)*p + 99) / 100
	if index <= 0 {
		index = 1
	}
	if index > len(values) {
		index = len(values)
	}
	return values[index-1]
}

func paramString(value any) string {
	switch v := value.(type) {
	case string:
		return v
	case fmt.Stringer:
		return v.String()
	default:
		if value == nil {
			return ""
		}
		return fmt.Sprintf("%v", value)
	}
}

func (h *harness) openTinodeSession(ctx context.Context, email, password string) (userRecord, string, string, string, error) {
	auth, err := h.pbUserAuth(ctx, email, password)
	if err != nil {
		return userRecord{}, "", "", "", err
	}

	lpURL := strings.TrimRight(h.cfg.TinodeBase, "/") + "/v0/channels/lp?apikey=" + h.cfg.TinodeAPIKey
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, lpURL, nil)
	if err != nil {
		return userRecord{}, "", "", "", err
	}
	resp, err := h.client.Do(req)
	if err != nil {
		return userRecord{}, "", "", "", err
	}
	defer resp.Body.Close()

	var created lpCtrl
	if err := json.NewDecoder(resp.Body).Decode(&created); err != nil {
		return userRecord{}, "", "", "", err
	}
	sid := paramString(created.Ctrl.Params["sid"])
	if sid == "" {
		return userRecord{}, "", "", "", errors.New("missing tinode sid")
	}

	if err := h.lpSend(ctx, sid, map[string]any{
		"hi": map[string]any{
			"id":   "1",
			"ver":  "0.25",
			"ua":   "load-real",
			"lang": "EN",
		},
	}); err != nil {
		return userRecord{}, "", "", "", err
	}
	if _, err := h.lpRecvCtrl(ctx, sid); err != nil {
		return userRecord{}, "", "", "", err
	}

	secretB64 := base64.StdEncoding.EncodeToString([]byte(auth.Token))
	if err := h.lpSend(ctx, sid, map[string]any{
		"login": map[string]any{
			"id":     "2",
			"scheme": "pb",
			"secret": secretB64,
		},
	}); err != nil {
		return userRecord{}, "", "", "", err
	}
	loginCtrl, err := h.lpRecvCtrl(ctx, sid)
	if err != nil {
		return userRecord{}, "", "", "", err
	}
	tinodeUserID := paramString(loginCtrl.Ctrl.Params["user"])
	if tinodeUserID == "" {
		return userRecord{}, "", "", "", errors.New("missing tinode user id after login")
	}

	return userRecord{ID: auth.Record.ID, Email: email}, auth.Token, tinodeUserID, sid, nil
}

func (h *harness) lpSend(ctx context.Context, sid string, body any) error {
	payload, err := json.Marshal(body)
	if err != nil {
		return err
	}
	url := strings.TrimRight(h.cfg.TinodeBase, "/") + "/v0/channels/lp?apikey=" + h.cfg.TinodeAPIKey + "&sid=" + sid
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, url, bytes.NewReader(payload))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := h.client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		data, _ := io.ReadAll(resp.Body)
		return fmt.Errorf("lp send http %d: %s", resp.StatusCode, strings.TrimSpace(string(data)))
	}
	return nil
}

func (h *harness) lpRecvCtrl(ctx context.Context, sid string) (lpCtrl, error) {
	url := strings.TrimRight(h.cfg.TinodeBase, "/") + "/v0/channels/lp?apikey=" + h.cfg.TinodeAPIKey + "&sid=" + sid
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return lpCtrl{}, err
	}
	resp, err := h.client.Do(req)
	if err != nil {
		return lpCtrl{}, err
	}
	defer resp.Body.Close()
	var ctrl lpCtrl
	if err := json.NewDecoder(resp.Body).Decode(&ctrl); err != nil {
		return lpCtrl{}, err
	}
	return ctrl, nil
}

func verifyKick(ctx context.Context, cfg config, pbToken, tinodeUserID, sid string) phaseResult {
	h := &harness{cfg: cfg, client: &http.Client{Timeout: 20 * time.Second}}
	if err := h.authSuperuser(ctx); err != nil {
		return phaseResult{Name: "users/kick-live-verify", Total: 1, Failures: 1, Examples: []string{err.Error()}}
	}
	start := time.Now()
	err := h.postJSON(ctx, "/api/tinode/users/kick", map[string]any{
		"tinode_user_ids": []string{tinodeUserID},
	}, nil)
	if err != nil {
		return phaseResult{Name: "users/kick-live-verify", Total: 1, Failures: 1, P50: time.Since(start), P95: time.Since(start), P99: time.Since(start), Max: time.Since(start), Examples: []string{err.Error()}}
	}
	ctrl, err := h.lpRecvCtrl(ctx, sid)
	if err != nil {
		return phaseResult{Name: "users/kick-live-verify", Total: 1, Failures: 1, P50: time.Since(start), P95: time.Since(start), P99: time.Since(start), Max: time.Since(start), Examples: []string{err.Error()}}
	}
	if ctrl.Ctrl.Code != 205 || ctrl.Ctrl.Text != "evicted" {
		return phaseResult{Name: "users/kick-live-verify", Total: 1, Failures: 1, P50: time.Since(start), P95: time.Since(start), P99: time.Since(start), Max: time.Since(start), Examples: []string{fmt.Sprintf("unexpected ctrl: %d %s", ctrl.Ctrl.Code, ctrl.Ctrl.Text)}}
	}
	return phaseResult{Name: "users/kick-live-verify", Total: 1, Success: 1, P50: time.Since(start), P95: time.Since(start), P99: time.Since(start), Max: time.Since(start)}
}

func verifySuspendAndRelogin(ctx context.Context, h *harness, email string) phaseResult {
	start := time.Now()
	body := map[string]any{
		"desired_state": "susp",
		"user_ids":      []string{h.users[0].ID},
		"notes":         "load suspend verify",
	}
	if err := h.postJSON(ctx, "/api/tinode/users/state", body, nil); err != nil {
		return phaseResult{Name: "users/state-live-verify", Total: 1, Failures: 1, Examples: []string{err.Error()}}
	}
	_, authErr := h.pbUserAuth(ctx, email, h.cfg.UserPass)
	if authErr != nil {
		// PB auth may still work, so ignore this branch.
	}

	// Verify Tinode login is denied.
	auth, err := h.pbUserAuth(ctx, email, h.cfg.UserPass)
	if err != nil {
		return phaseResult{Name: "users/state-live-verify", Total: 1, Failures: 1, Examples: []string{err.Error()}}
	}
	lpURL := strings.TrimRight(h.cfg.TinodeBase, "/") + "/v0/channels/lp?apikey=" + h.cfg.TinodeAPIKey
	req, _ := http.NewRequestWithContext(ctx, http.MethodPost, lpURL, nil)
	resp, err := h.client.Do(req)
	if err != nil {
		return phaseResult{Name: "users/state-live-verify", Total: 1, Failures: 1, Examples: []string{err.Error()}}
	}
	defer resp.Body.Close()
	var created lpCtrl
	if err := json.NewDecoder(resp.Body).Decode(&created); err != nil {
		return phaseResult{Name: "users/state-live-verify", Total: 1, Failures: 1, Examples: []string{err.Error()}}
	}
	sid := paramString(created.Ctrl.Params["sid"])
	_ = h.lpSend(ctx, sid, map[string]any{"hi": map[string]any{"id": "1", "ver": "0.25", "ua": "load-real", "lang": "EN"}})
	_, _ = h.lpRecvCtrl(ctx, sid)
	secretB64 := base64.StdEncoding.EncodeToString([]byte(auth.Token))
	_ = h.lpSend(ctx, sid, map[string]any{"login": map[string]any{"id": "2", "scheme": "pb", "secret": secretB64}})
	ctrl, err := h.lpRecvCtrl(ctx, sid)
	restoreErr := h.postJSON(ctx, "/api/tinode/users/state", map[string]any{
		"desired_state": "ok",
		"user_ids":      []string{h.users[0].ID},
		"notes":         "load suspend restore",
	}, nil)
	if err != nil {
		return phaseResult{Name: "users/state-live-verify", Total: 1, Failures: 1, Examples: []string{err.Error()}}
	}
	if restoreErr != nil {
		return phaseResult{Name: "users/state-live-verify", Total: 1, Failures: 1, Examples: []string{restoreErr.Error()}}
	}
	if err != nil {
		return phaseResult{Name: "users/state-live-verify", Total: 1, Failures: 1, Examples: []string{err.Error()}}
	}
	if ctrl.Ctrl.Code == 200 {
		return phaseResult{Name: "users/state-live-verify", Total: 1, Failures: 1, Examples: []string{"suspended user unexpectedly logged in"}}
	}
	d := time.Since(start)
	return phaseResult{Name: "users/state-live-verify", Total: 1, Success: 1, P50: d, P95: d, P99: d, Max: d}
}

func (h *harness) verifyTopicDeletion(ctx context.Context) phaseResult {
	start := time.Now()
	failures := 0
	examples := make([]string, 0, 3)
	for _, topic := range h.topics {
		err := h.getExpect404(ctx, "/api/collections/tinode_topics/records/"+topic.ID)
		if err != nil {
			failures++
			if len(examples) < 3 {
				examples = append(examples, err.Error())
			}
		}
	}
	d := time.Since(start)
	return phaseResult{
		Name:     "topics/delete-verify",
		Total:    len(h.topics),
		Success:  len(h.topics) - failures,
		Failures: failures,
		P50:      d,
		P95:      d,
		P99:      d,
		Max:      d,
		Examples: examples,
	}
}

func (h *harness) getExpect404(ctx context.Context, path string) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, strings.TrimRight(h.cfg.PBBase, "/")+path, nil)
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", h.token)
	resp, err := h.client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusNotFound {
		data, _ := io.ReadAll(resp.Body)
		return fmt.Errorf("%s expected 404, got %d: %s", path, resp.StatusCode, strings.TrimSpace(string(data)))
	}
	return nil
}

func printResults(results []phaseResult) {
	fmt.Println("真实环境压测结果")
	for _, result := range results {
		fmt.Printf("- %s total=%d ok=%d fail=%d p50=%s p95=%s p99=%s max=%s\n",
			result.Name, result.Total, result.Success, result.Failures, result.P50, result.P95, result.P99, result.Max)
		for _, example := range result.Examples {
			fmt.Printf("  err: %s\n", example)
		}
	}
}
