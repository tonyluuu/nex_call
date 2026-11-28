package xiaozhi

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/coder/websocket"
)

func TestIdentityPersisted(t *testing.T) {
	dir := t.TempDir()
	first, err := New(Config{StateDir: dir, DeviceID: "02:00:00:00:00:01", ClientID: "11111111-2222-4333-8444-555555555555"})
	if err != nil {
		t.Fatal(err)
	}
	second, err := New(Config{StateDir: dir})
	if err != nil {
		t.Fatal(err)
	}
	if second.id.DeviceID != first.id.DeviceID || second.id.ClientID != first.id.ClientID {
		t.Fatalf("identity changed: %+v %+v", first.id, second.id)
	}
	info, err := os.Stat(filepath.Join(dir, "xiaozhi.json"))
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm() != 0o600 {
		t.Fatalf("mode %o", info.Mode().Perm())
	}
}

func TestActivateURLAndAuthorization(t *testing.T) {
	if got := activateURL("https://api.tenclass.net/xiaozhi/ota/"); got != "https://api.tenclass.net/xiaozhi/ota/activate" {
		t.Fatal(got)
	}
	if got := authorization("tok"); got != "Bearer tok" {
		t.Fatal(got)
	}
	if got := authorization("Bearer tok"); got != "Bearer tok" {
		t.Fatal(got)
	}
	if authorization("  ") != "" {
		t.Fatal("blank token")
	}
}

type fakeCloud struct {
	srv      *httptest.Server
	got      chan map[string]any
	mu       sync.Mutex
	conn     *websocket.Conn
	otaHits  atomic.Int32
	rejected atomic.Int32
	// release 挡住第一次激活，方便测试读到验证码。nil 表示立即成功。
	release <-chan struct{}
	// token 按第几次 OTA 返回。空字符串用 "good"。
	tokens []string
}

func newFakeCloud(t *testing.T, release <-chan struct{}, tokens []string) *fakeCloud {
	t.Helper()
	f := &fakeCloud{got: make(chan map[string]any, 32), release: release, tokens: tokens}
	f.srv = httptest.NewServer(http.HandlerFunc(f.serve))
	t.Cleanup(f.srv.Close)
	return f
}

func (f *fakeCloud) tokenFor(hit int) string {
	if len(f.tokens) == 0 {
		return "good"
	}
	if hit-1 < len(f.tokens) {
		return f.tokens[hit-1]
	}
	return f.tokens[len(f.tokens)-1]
}

func (f *fakeCloud) serve(w http.ResponseWriter, r *http.Request) {
	if r.Header.Get("Device-Id") != "02:00:00:00:00:01" || r.Header.Get("Client-Id") == "" {
		http.Error(w, "identity", http.StatusBadRequest)
		return
	}
	switch {
	case strings.HasSuffix(r.URL.Path, "/activate"):
		if r.Header.Get("Activation-Version") != "1" {
			http.Error(w, "activation", http.StatusBadRequest)
			return
		}
		if f.release != nil {
			select {
			case <-f.release:
			case <-r.Context().Done():
				return
			}
		}
		w.WriteHeader(http.StatusOK)
	case strings.Contains(r.URL.Path, "/ota"):
		if r.Header.Get("Activation-Version") != "1" {
			http.Error(w, "activation", http.StatusBadRequest)
			return
		}
		hit := int(f.otaHits.Add(1))
		if hit == 1 && f.release != nil {
			_ = json.NewEncoder(w).Encode(map[string]any{
				"activation": map[string]string{"code": "654321", "message": "xiaozhi.me"},
			})
			return
		}
		wsURL := "ws" + strings.TrimPrefix(f.srv.URL, "http") + "/ws"
		_ = json.NewEncoder(w).Encode(map[string]any{
			"websocket": map[string]string{"url": wsURL, "token": f.tokenFor(hit)},
		})
	case r.URL.Path == "/ws":
		f.accept(w, r)
	default:
		http.NotFound(w, r)
	}
}

func (f *fakeCloud) accept(w http.ResponseWriter, r *http.Request) {
	if r.Header.Get("Protocol-Version") != "1" || r.Header.Get("Authorization") != "Bearer good" {
		f.rejected.Add(1)
		http.Error(w, "no", http.StatusUnauthorized)
		return
	}
	conn, err := websocket.Accept(w, r, &websocket.AcceptOptions{InsecureSkipVerify: true})
	if err != nil {
		return
	}
	f.mu.Lock()
	f.conn = conn
	f.mu.Unlock()
	go func() {
		defer conn.CloseNow()
		ctx := context.Background()
		for {
			typ, data, err := conn.Read(ctx)
			if err != nil {
				return
			}
			if typ != websocket.MessageText {
				continue
			}
			var m map[string]any
			if json.Unmarshal(data, &m) != nil {
				continue
			}
			f.got <- m
			if m["type"] == "hello" {
				body := []byte(`{"type":"hello","transport":"websocket","session_id":"sess-1","audio_params":{"format":"opus","sample_rate":24000,"channels":1,"frame_duration":60}}`)
				_ = conn.Write(ctx, websocket.MessageText, body)
			}
		}
	}()
}

func (f *fakeCloud) send(t *testing.T, body string) {
	t.Helper()
	f.mu.Lock()
	conn := f.conn
	f.mu.Unlock()
	if conn == nil {
		t.Fatal("no websocket")
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	if err := conn.Write(ctx, websocket.MessageText, []byte(body)); err != nil {
		t.Fatal(err)
	}
}

func (f *fakeCloud) closeConn() {
	f.mu.Lock()
	conn := f.conn
	f.conn = nil
	f.mu.Unlock()
	if conn != nil {
		conn.CloseNow()
	}
}

func startClient(t *testing.T, cloud *fakeCloud) (*Client, string) {
	t.Helper()
	dir := t.TempDir()
	status := filepath.Join(dir, "status")
	client, err := New(Config{
		OTAURL:       cloud.srv.URL + "/xiaozhi/ota/",
		StateDir:     dir,
		StatusFile:   status,
		DeviceID:     "02:00:00:00:00:01",
		ClientID:     "11111111-2222-4333-8444-555555555555",
		PollInterval: 20 * time.Millisecond,
		Retry:        20 * time.Millisecond,
	})
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	t.Cleanup(func() {
		cancel()
		<-done
	})
	go func() {
		defer close(done)
		client.Run(ctx)
	}()
	return client, status
}

func waitMsg(t *testing.T, got <-chan map[string]any, typ string) map[string]any {
	t.Helper()
	deadline := time.After(4 * time.Second)
	for {
		select {
		case m := <-got:
			if m["type"] == typ {
				return m
			}
		case <-deadline:
			t.Fatalf("timeout waiting for %s", typ)
			return nil
		}
	}
}

func waitStatus(t *testing.T, path, phase string) Status {
	t.Helper()
	deadline := time.Now().Add(4 * time.Second)
	var last []byte
	for time.Now().Before(deadline) {
		b, err := os.ReadFile(path)
		last = b
		if err == nil {
			var st Status
			if json.Unmarshal(b, &st) == nil && st.Phase == phase {
				return st
			}
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("timeout waiting for phase %s, file %s", phase, last)
	return Status{}
}

func TestConnectedWrittenToStatus(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "status")
	c, err := New(Config{OTAURL: "http://127.0.0.1:1/", StateDir: dir, StatusFile: path})
	if err != nil {
		t.Fatal(err)
	}
	read := func() Status {
		b, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		var st Status
		if err := json.Unmarshal(b, &st); err != nil {
			t.Fatal(err)
		}
		return st
	}
	c.setConnected(true)
	if !read().Connected {
		t.Fatal("want connected")
	}
	c.setConnected(false)
	if read().Connected {
		t.Fatal("want disconnected")
	}
}

func waitCapture(t *testing.T, c *Client, want bool) {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		if c.AcceptCapture() == want {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("AcceptCapture=%v want %v", c.AcceptCapture(), want)
}

func TestBindThenListenPauseAndReconnect(t *testing.T) {
	release := make(chan struct{})
	cloud := newFakeCloud(t, release, nil)
	client, status := startClient(t, cloud)

	st := waitStatus(t, status, PhaseBinding)
	if st.Code != "654321" {
		t.Fatalf("code %+v", st)
	}
	close(release)

	hello := waitMsg(t, cloud.got, "hello")
	params, _ := hello["audio_params"].(map[string]any)
	if params["format"] != "opus" || params["sample_rate"] != float64(16000) || params["frame_duration"] != float64(60) {
		t.Fatalf("hello audio %+v", params)
	}
	if hello["version"] != float64(1) || hello["transport"] != "websocket" {
		t.Fatalf("hello %+v", hello)
	}

	client.Resume()
	listen := waitMsg(t, cloud.got, "listen")
	if listen["state"] != "start" || listen["mode"] != "auto" || listen["session_id"] != "sess-1" {
		t.Fatalf("listen %+v", listen)
	}
	waitCapture(t, client, true)
	if st := waitStatus(t, status, PhaseListening); !st.Connected {
		t.Fatalf("listening after hello should be connected %+v", st)
	}

	cloud.send(t, `{"type":"tts","state":"start","sample_rate":24000}`)
	waitCapture(t, client, false)
	waitStatus(t, status, PhaseSpeaking)

	cloud.send(t, `{"type":"tts","state":"stop"}`)
	again := waitMsg(t, cloud.got, "listen")
	if again["state"] != "start" || again["mode"] != "auto" {
		t.Fatalf("listen after tts %+v", again)
	}
	waitCapture(t, client, true)

	client.Pause()
	sawAbort, sawStop := false, false
	deadline := time.After(3 * time.Second)
	for !sawAbort || !sawStop {
		select {
		case m := <-cloud.got:
			switch m["type"] {
			case "abort":
				sawAbort = true
				if m["reason"] != "user_interruption" {
					t.Fatalf("abort %+v", m)
				}
			case "listen":
				if m["state"] == "stop" {
					sawStop = true
				}
			}
		case <-deadline:
			t.Fatalf("abort=%v stop=%v", sawAbort, sawStop)
		}
	}
	waitCapture(t, client, false)
	waitStatus(t, status, PhasePaused)

	cloud.closeConn()
	client.Resume()
	hello = waitMsg(t, cloud.got, "hello")
	if hello["type"] != "hello" {
		t.Fatalf("reconnect hello %+v", hello)
	}
	listen = waitMsg(t, cloud.got, "listen")
	if listen["state"] != "start" {
		t.Fatalf("reconnect listen %+v", listen)
	}
	waitCapture(t, client, true)
}

func TestRestartReconnectsWithoutWaiting(t *testing.T) {
	cloud := newFakeCloud(t, nil, nil)
	client, status := startClient(t, cloud)
	client.Resume()
	waitMsg(t, cloud.got, "hello")
	waitMsg(t, cloud.got, "listen")
	waitStatus(t, status, PhaseListening)

	client.Restart()
	hello := waitMsg(t, cloud.got, "hello")
	if hello["type"] != "hello" {
		t.Fatalf("restart hello %+v", hello)
	}
	listen := waitMsg(t, cloud.got, "listen")
	if listen["state"] != "start" || listen["mode"] != "auto" {
		t.Fatalf("restart listen %+v", listen)
	}
	waitStatus(t, status, PhaseListening)
}

func TestUnauthorizedRefreshesToken(t *testing.T) {
	cloud := newFakeCloud(t, nil, []string{"bad", "good"})
	client, _ := startClient(t, cloud)
	client.Resume()
	hello := waitMsg(t, cloud.got, "hello")
	if hello["transport"] != "websocket" {
		t.Fatalf("%+v", hello)
	}
	if cloud.rejected.Load() == 0 {
		t.Fatal("expected the bad token to be rejected")
	}
	waitCapture(t, client, true)
}

func TestDialogueSurvivesPhaseChange(t *testing.T) {
	dir := t.TempDir()
	status := filepath.Join(dir, "status")
	client, err := New(Config{
		StateDir:   dir,
		StatusFile: status,
		DeviceID:   "02:00:00:00:00:01",
		ClientID:   "11111111-2222-4333-8444-555555555555",
	})
	if err != nil {
		t.Fatal(err)
	}
	client.addLine("user", " 你好 ")
	client.addLine("user", "你好")
	client.setPhase(PhaseSpeaking, "", "")
	client.addLine("assistant", "我在")
	body, err := os.ReadFile(status)
	if err != nil {
		t.Fatal(err)
	}
	var st Status
	if err := json.Unmarshal(body, &st); err != nil {
		t.Fatal(err)
	}
	if st.Phase != PhaseSpeaking || len(st.Lines) != 2 || st.Lines[0].Text != "你好" || st.Lines[1].Role != "assistant" {
		t.Fatalf("%+v", st)
	}
	if st.Lines[0].Time <= 0 || st.Lines[1].Time < st.Lines[0].Time {
		t.Fatalf("time %+v", st.Lines)
	}
}

func TestDialoguePersistsAndCaps(t *testing.T) {
	dir := t.TempDir()
	status := filepath.Join(dir, "status")
	client, err := New(Config{
		StateDir:   dir,
		StatusFile: status,
		DeviceID:   "02:00:00:00:00:01",
		ClientID:   "11111111-2222-4333-8444-555555555555",
	})
	if err != nil {
		t.Fatal(err)
	}
	for i := 0; i < maxDialogueLines+5; i++ {
		client.addLine("user", strings.Repeat("a", i+1))
	}
	info, err := os.Stat(filepath.Join(dir, "xiaozhi-dialogue.json"))
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm() != 0o600 {
		t.Fatalf("mode %o", info.Mode().Perm())
	}
	again, err := New(Config{
		StateDir:   dir,
		StatusFile: filepath.Join(dir, "status-again"),
		DeviceID:   "02:00:00:00:00:01",
		ClientID:   "11111111-2222-4333-8444-555555555555",
	})
	if err != nil {
		t.Fatal(err)
	}
	again.setPhase(PhaseListening, "", "")
	body, err := os.ReadFile(filepath.Join(dir, "status-again"))
	if err != nil {
		t.Fatal(err)
	}
	var st Status
	if err := json.Unmarshal(body, &st); err != nil {
		t.Fatal(err)
	}
	if len(st.Lines) != maxDialogueLines || st.Lines[0].Text != strings.Repeat("a", 6) || st.Lines[0].Time <= 0 {
		t.Fatalf("len %d first %+v", len(st.Lines), st.Lines[0])
	}
}

func TestDialogueIgnoresCorruptFile(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "xiaozhi-dialogue.json"), []byte("nope"), 0o600); err != nil {
		t.Fatal(err)
	}
	client, err := New(Config{
		StateDir: dir,
		DeviceID: "02:00:00:00:00:01",
		ClientID: "11111111-2222-4333-8444-555555555555",
	})
	if err != nil {
		t.Fatal(err)
	}
	client.mu.Lock()
	n := len(client.lines)
	client.mu.Unlock()
	if n != 0 {
		t.Fatalf("lines %d", n)
	}
}

func TestDialogueDropsToolCalls(t *testing.T) {
	dir := t.TempDir()
	status := filepath.Join(dir, "status")
	client, err := New(Config{
		StateDir:   dir,
		StatusFile: status,
		DeviceID:   "02:00:00:00:00:01",
		ClientID:   "11111111-2222-4333-8444-555555555555",
	})
	if err != nil {
		t.Fatal(err)
	}
	client.addLine("assistant", "% get_weather...")
	client.addLine("assistant", `get_weather({"city":"中国北京市","type":"now"})`)
	client.addLine("assistant", "北京现在多云。")
	body, err := os.ReadFile(filepath.Join(dir, "xiaozhi-dialogue.json"))
	if err != nil {
		t.Fatal(err)
	}
	var lines []Line
	if err := json.Unmarshal(body, &lines); err != nil {
		t.Fatal(err)
	}
	if len(lines) != 1 || lines[0].Text != "北京现在多云。" {
		t.Fatalf("%+v", lines)
	}

	stored := []Line{
		{Role: "user", Text: "明天天气。", Time: 10},
		{Role: "assistant", Text: "% get_weather...", Time: 11},
		{Role: "assistant", Text: "明天是晴天。", Time: 12},
	}
	raw, err := json.Marshal(stored)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "xiaozhi-dialogue.json"), raw, 0o600); err != nil {
		t.Fatal(err)
	}
	again, err := New(Config{
		StateDir:   dir,
		StatusFile: filepath.Join(dir, "status-again"),
		DeviceID:   "02:00:00:00:00:01",
		ClientID:   "11111111-2222-4333-8444-555555555555",
	})
	if err != nil {
		t.Fatal(err)
	}
	again.setPhase(PhaseListening, "", "")
	body, err = os.ReadFile(filepath.Join(dir, "status-again"))
	if err != nil {
		t.Fatal(err)
	}
	var st Status
	if err := json.Unmarshal(body, &st); err != nil {
		t.Fatal(err)
	}
	if len(st.Lines) != 2 || st.Lines[1].Text != "明天是晴天。" {
		t.Fatalf("%+v", st.Lines)
	}
}
