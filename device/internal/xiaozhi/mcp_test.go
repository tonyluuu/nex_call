package xiaozhi

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/coder/websocket"
)

type musicHit struct {
	path string
	body map[string]string
}

func TestMCPServesToolsOverEndpoint(t *testing.T) {
	hits := make(chan musicHit, 4)
	music := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body map[string]string
		raw, _ := io.ReadAll(r.Body)
		if len(raw) > 0 {
			_ = json.Unmarshal(raw, &body)
		}
		hits <- musicHit{path: r.URL.Path, body: body}
		w.WriteHeader(http.StatusAccepted)
	}))
	t.Cleanup(music.Close)

	replies := make(chan map[string]any, 8)
	endpoint := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("token") != "secret" {
			http.Error(w, "no", http.StatusUnauthorized)
			return
		}
		conn, err := websocket.Accept(w, r, &websocket.AcceptOptions{InsecureSkipVerify: true})
		if err != nil {
			return
		}
		defer conn.CloseNow()
		ctx := r.Context()
		send := func(msg string) {
			if err := conn.Write(ctx, websocket.MessageText, []byte(msg)); err != nil {
				t.Error(err)
			}
		}
		read := func() {
			_, data, err := conn.Read(ctx)
			if err != nil {
				return
			}
			var m map[string]any
			_ = json.Unmarshal(data, &m)
			replies <- m
		}
		send(`{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2024-11-05"}}`)
		read()
		send(`{"jsonrpc":"2.0","method":"notifications/initialized"}`)
		send(`{"jsonrpc":"2.0","id":2,"method":"tools/list"}`)
		read()
		send(`{"jsonrpc":"2.0","id":3,"method":"tools/call","params":{"name":"play_test_music","arguments":{}}}`)
		read()
		send(`{"jsonrpc":"2.0","id":4,"method":"tools/call","params":{"name":"stop_music","arguments":{}}}`)
		read()
		send(`{"jsonrpc":"2.0","id":5,"method":"ping"}`)
		read()
		send(`{"jsonrpc":"2.0","id":6,"method":"nope"}`)
		read()
		<-ctx.Done()
	}))
	t.Cleanup(endpoint.Close)

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	states := make(chan string, 16)
	m := NewMCP(MCPConfig{
		Endpoint: "ws" + strings.TrimPrefix(endpoint.URL, "http") + "/mcp/?token=secret",
		MusicURL: music.URL + "/",
		TestURL:  "https://example.com/test.mp3",
		Retry:    10 * time.Millisecond,
		OnStatus: func(s string) { states <- s },
	})
	go m.Run(ctx)

	next := func() map[string]any {
		t.Helper()
		select {
		case r := <-replies:
			return r
		case <-time.After(3 * time.Second):
			t.Fatal("no reply")
			return nil
		}
	}
	init := next()
	result := init["result"].(map[string]any)
	if init["id"].(float64) != 1 || result["protocolVersion"] != "2024-11-05" {
		t.Fatalf("initialize %+v", init)
	}
	if _, ok := result["capabilities"].(map[string]any)["tools"]; !ok {
		t.Fatalf("capabilities %+v", result)
	}

	list := next()
	tools := list["result"].(map[string]any)["tools"].([]any)
	names := []string{}
	for _, tool := range tools {
		names = append(names, tool.(map[string]any)["name"].(string))
	}
	if strings.Join(names, ",") != "play_test_music,stop_music,get_speaker_volume,set_speaker_volume" {
		t.Fatalf("tools %v", names)
	}

	play := next()
	if play["id"].(float64) != 3 || play["result"].(map[string]any)["isError"] != false {
		t.Fatalf("play %+v", play)
	}
	hit := <-hits
	if hit.path != "/api/xiaozhi/play_url" || hit.body["url"] != "https://example.com/test.mp3" || hit.body["title"] != "测试音乐" {
		t.Fatalf("music hit %+v", hit)
	}

	stop := next()
	if stop["result"].(map[string]any)["isError"] != false {
		t.Fatalf("stop %+v", stop)
	}
	if hit := <-hits; hit.path != "/api/stop" {
		t.Fatalf("stop hit %+v", hit)
	}

	if ping := next(); ping["id"].(float64) != 5 || ping["result"] == nil {
		t.Fatalf("ping %+v", ping)
	}
	if bad := next(); bad["error"].(map[string]any)["code"].(float64) != -32601 {
		t.Fatalf("unknown %+v", bad)
	}
	if a, b := <-states, <-states; a != "connecting" || b != "connected" {
		t.Fatalf("status %s then %s", a, b)
	}
}

func TestMCPReportsMusicFailure(t *testing.T) {
	music := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "down", http.StatusBadGateway)
	}))
	t.Cleanup(music.Close)
	m := NewMCP(MCPConfig{MusicURL: music.URL, TestURL: "https://example.com/a.mp3"})
	res := m.call(context.Background(), "play_test_music", nil)
	if !res.IsError || len(res.Content) != 1 {
		t.Fatalf("%+v", res)
	}
	if res := NewMCP(MCPConfig{MusicURL: music.URL}).call(context.Background(), "play_test_music", nil); !res.IsError {
		t.Fatalf("missing url %+v", res)
	}
}

func TestMCPSpeakerVolume(t *testing.T) {
	var hits []struct {
		method string
		body   map[string]any
	}
	music := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body map[string]any
		raw, _ := io.ReadAll(r.Body)
		if len(raw) > 0 {
			_ = json.Unmarshal(raw, &body)
		}
		hits = append(hits, struct {
			method string
			body   map[string]any
		}{r.Method, body})
		if r.URL.Path != "/api/levels" {
			http.NotFound(w, r)
			return
		}
		speaker := 80.0
		if r.Method == http.MethodPost {
			speaker, _ = body["speaker"].(float64)
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"speaker": speaker, "mic": 55})
	}))
	t.Cleanup(music.Close)
	m := NewMCP(MCPConfig{MusicURL: music.URL})

	got := m.call(context.Background(), "get_speaker_volume", nil)
	if got.IsError || got.Content[0].Text != "当前喇叭音量是 80%。" {
		t.Fatalf("get %+v", got)
	}
	if hits[0].method != http.MethodGet {
		t.Fatalf("get hit %+v", hits[0])
	}

	set := m.call(context.Background(), "set_speaker_volume", json.RawMessage(`{"volume":40}`))
	if set.IsError || set.Content[0].Text != "喇叭音量已调到 40%。" {
		t.Fatalf("set %+v", set)
	}
	if hits[1].method != http.MethodPost || hits[1].body["speaker"] != float64(40) || hits[1].body["beep"] != true {
		t.Fatalf("set hit %+v", hits[1])
	}

	before := len(hits)
	for _, raw := range []string{"", "null", "{}", `{"volume":201}`, `{"volume":-1}`, `{"volume":40.5}`, `{"volume":"40"}`, `{"volume":true}`} {
		var args json.RawMessage
		if raw != "" {
			args = json.RawMessage(raw)
		}
		bad := m.call(context.Background(), "set_speaker_volume", args)
		if !bad.IsError {
			t.Fatalf("accepted %s: %+v", raw, bad)
		}
	}
	if len(hits) != before {
		t.Fatalf("invalid volume reached music: %d hits", len(hits)-before)
	}
}

func TestRedactEndpoint(t *testing.T) {
	got := redactEndpoint("wss://api.xiaozhi.me/mcp/?token=abc.def")
	if got != "wss://api.xiaozhi.me/mcp/" || strings.Contains(got, "abc") {
		t.Fatal(got)
	}
}
