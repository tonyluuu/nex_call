package xiaozhi

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"math"
	"math/rand/v2"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/coder/websocket"
)

const mcpProtocolVersion = "2024-11-05"

// MCPConfig 是控制台「MCP 接入点」的配置。Endpoint 里带着访问令牌，不能写进日志。
type MCPConfig struct {
	Endpoint string
	MusicURL string
	TestURL  string
	Retry    time.Duration
	// OnStatus 收到 connecting 或 connected，给音乐页的状态栏用。
	OnStatus func(string)
}

// MCP 主动连接小智的 MCP 接入点，把香橙派上的工具注册给智能体。
// 在这条连接上本端是 MCP 服务端：回应 initialize、tools/list、tools/call 和 ping。
type MCP struct {
	cfg  MCPConfig
	http *http.Client
}

func NewMCP(cfg MCPConfig) *MCP {
	if cfg.Retry <= 0 {
		cfg.Retry = defaultRetry
	}
	cfg.MusicURL = strings.TrimRight(cfg.MusicURL, "/")
	return &MCP{cfg: cfg, http: &http.Client{Timeout: 5 * time.Second}}
}

func (m *MCP) Run(ctx context.Context) {
	backoff := m.cfg.Retry
	for {
		start := time.Now()
		err := m.serve(ctx)
		if ctx.Err() != nil {
			return
		}
		if time.Since(start) > time.Minute {
			backoff = m.cfg.Retry
		}
		wait := backoff/2 + rand.N(backoff/2+1)
		slog.Warn("xiaozhi mcp disconnected, retrying", "endpoint", redactEndpoint(m.cfg.Endpoint), "err", err, "in", wait.Round(time.Millisecond))
		if !sleep(ctx, wait) {
			return
		}
		backoff = min(backoff*2, maxRetry)
	}
}

func (m *MCP) report(state string) {
	if m.cfg.OnStatus != nil {
		m.cfg.OnStatus(state)
	}
}

func (m *MCP) serve(ctx context.Context) error {
	m.report("connecting")
	defer m.report("connecting")
	dialCtx, cancel := context.WithTimeout(ctx, 15*time.Second)
	conn, _, err := websocket.Dial(dialCtx, m.cfg.Endpoint, nil)
	cancel()
	if err != nil {
		return err
	}
	defer conn.CloseNow()
	conn.SetReadLimit(1 << 20)
	slog.Info("xiaozhi mcp connected", "endpoint", redactEndpoint(m.cfg.Endpoint))
	m.report("connected")
	for {
		typ, data, err := conn.Read(ctx)
		if err != nil {
			return err
		}
		if typ != websocket.MessageText {
			continue
		}
		reply, ok := m.handle(ctx, data)
		if !ok {
			continue
		}
		if err := writeJSON(ctx, conn, reply); err != nil {
			return err
		}
	}
}

type rpcRequest struct {
	ID     json.RawMessage `json:"id"`
	Method string          `json:"method"`
	Params json.RawMessage `json:"params"`
}

type rpcError struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
}

type rpcReply struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id"`
	Result  any             `json:"result,omitempty"`
	Error   *rpcError       `json:"error,omitempty"`
}

type mcpTool struct {
	Name        string         `json:"name"`
	Description string         `json:"description"`
	InputSchema map[string]any `json:"inputSchema"`
}

type toolText struct {
	Type string `json:"type"`
	Text string `json:"text"`
}

type toolResult struct {
	Content []toolText `json:"content"`
	IsError bool       `json:"isError"`
}

// handle 返回要发回的应答。通知和无法解析的消息不需要回应。
func (m *MCP) handle(ctx context.Context, data []byte) (rpcReply, bool) {
	var req rpcRequest
	if err := json.Unmarshal(data, &req); err != nil {
		slog.Warn("xiaozhi mcp json", "err", err)
		return rpcReply{}, false
	}
	if len(req.ID) == 0 || string(req.ID) == "null" {
		return rpcReply{}, false
	}
	reply := rpcReply{JSONRPC: "2.0", ID: req.ID}
	switch req.Method {
	case "initialize":
		var p struct {
			ProtocolVersion string `json:"protocolVersion"`
		}
		_ = json.Unmarshal(req.Params, &p)
		version := p.ProtocolVersion
		if version == "" {
			version = mcpProtocolVersion
		}
		reply.Result = map[string]any{
			"protocolVersion": version,
			"capabilities":    map[string]any{"tools": map[string]any{}},
			"serverInfo":      map[string]string{"name": "nexcall-orangepi", "version": "1.0.0"},
		}
	case "ping":
		reply.Result = map[string]any{}
	case "tools/list":
		reply.Result = map[string]any{"tools": m.tools()}
	case "tools/call":
		var p struct {
			Name      string          `json:"name"`
			Arguments json.RawMessage `json:"arguments"`
		}
		if err := json.Unmarshal(req.Params, &p); err != nil {
			reply.Error = &rpcError{Code: -32602, Message: "invalid params"}
			break
		}
		reply.Result = m.call(ctx, p.Name, p.Arguments)
	default:
		reply.Error = &rpcError{Code: -32601, Message: "method not found: " + req.Method}
	}
	return reply, true
}

func (m *MCP) tools() []mcpTool {
	empty := map[string]any{"type": "object", "properties": map[string]any{}}
	return []mcpTool{
		{
			Name:        "play_test_music",
			Description: "在香橙派的喇叭上播放一首测试音乐。用户说想听测试音乐、试一下放歌时调用。音乐会在你说完话后开始。",
			InputSchema: empty,
		},
		{
			Name:        "stop_music",
			Description: "停止香橙派上正在播放的音乐。用户说停止播放、别放了、关掉音乐时调用。",
			InputSchema: empty,
		},
		{
			Name:        "get_speaker_volume",
			Description: "查询香橙派喇叭当前的系统音量。用户问现在音量多少、喇叭开多大时调用。返回 0 到 200 的百分比，100 是正常满音量，超过 100 是软件增益。",
			InputSchema: empty,
		},
		{
			Name:        "set_speaker_volume",
			Description: "设置香橙派喇叭的系统音量。用户说把音量调到某个数、大声一点、小声一点时调用。volume 是 0 到 200 的整数，100 是正常满音量，超过 100 会更大声。用户没给具体数字时，先调用 get_speaker_volume，再把当前值加 10 或减 10（不超过 0 到 200）后调用本工具。设好后喇叭会短滴一声。",
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"volume": map[string]any{
						"type":        "integer",
						"minimum":     0,
						"maximum":     200,
						"description": "喇叭音量百分比，0 到 200",
					},
				},
				"required": []string{"volume"},
			},
		},
	}
}

func (m *MCP) call(ctx context.Context, name string, arguments json.RawMessage) toolResult {
	slog.Info("xiaozhi mcp tool", "name", name)
	switch name {
	case "play_test_music":
		if m.cfg.TestURL == "" {
			return toolFailure("没有配置测试音乐地址。")
		}
		body := map[string]string{"url": m.cfg.TestURL, "title": "测试音乐"}
		if _, err := m.post(ctx, "/api/xiaozhi/play_url", body); err != nil {
			slog.Warn("xiaozhi mcp play", "err", err)
			return toolFailure("音乐服务没有响应，暂时放不了。")
		}
		return toolSuccess("测试音乐正在加载，几秒后在香橙派上开始播放。")
	case "stop_music":
		if _, err := m.post(ctx, "/api/stop", nil); err != nil {
			slog.Warn("xiaozhi mcp stop", "err", err)
			return toolFailure("音乐服务没有响应，没能停止。")
		}
		return toolSuccess("音乐已停止。")
	case "get_speaker_volume":
		body, err := m.get(ctx, "/api/levels")
		if err != nil {
			slog.Warn("xiaozhi mcp volume", "err", err)
			return toolFailure("音乐服务没有响应，读不到音量。")
		}
		level, ok := speakerLevel(body)
		if !ok {
			return toolFailure("音乐服务没有返回喇叭音量。")
		}
		return toolSuccess(fmt.Sprintf("当前喇叭音量是 %d%%。", level))
	case "set_speaker_volume":
		level, err := parseSpeakerVolume(arguments)
		if err != nil {
			return toolFailure("音量需要是 0 到 200 的整数。")
		}
		body, err := m.post(ctx, "/api/levels", map[string]any{"speaker": level, "beep": true})
		if err != nil {
			slog.Warn("xiaozhi mcp volume", "err", err)
			return toolFailure("音乐服务没有响应，没能调节音量。")
		}
		applied, ok := speakerLevel(body)
		if !ok {
			return toolFailure("音乐服务没有返回喇叭音量。")
		}
		return toolSuccess(fmt.Sprintf("喇叭音量已调到 %d%%。", applied))
	default:
		return toolFailure("没有这个工具：" + name)
	}
}

// parseSpeakerVolume 只接受 0 到 200 的整数。缺参数、小数或超出范围都拒绝，避免悄悄改成别的音量。
func parseSpeakerVolume(raw json.RawMessage) (int, error) {
	if len(raw) == 0 || string(raw) == "null" {
		return 0, fmt.Errorf("missing volume")
	}
	var args struct {
		Volume json.RawMessage `json:"volume"`
	}
	if err := json.Unmarshal(raw, &args); err != nil || len(args.Volume) == 0 || string(args.Volume) == "null" {
		return 0, fmt.Errorf("missing volume")
	}
	var n float64
	if err := json.Unmarshal(args.Volume, &n); err != nil || math.IsNaN(n) || n != math.Trunc(n) || n < 0 || n > 200 {
		return 0, fmt.Errorf("volume out of range")
	}
	return int(n), nil
}

func speakerLevel(body map[string]any) (int, bool) {
	if body == nil {
		return 0, false
	}
	n, ok := body["speaker"].(float64)
	if !ok || math.IsNaN(n) || n != math.Trunc(n) {
		return 0, false
	}
	return int(n), true
}

func (m *MCP) get(ctx context.Context, path string) (map[string]any, error) {
	return m.exchange(ctx, http.MethodGet, path, nil)
}

func (m *MCP) post(ctx context.Context, path string, body any) (map[string]any, error) {
	return m.exchange(ctx, http.MethodPost, path, body)
}

func (m *MCP) exchange(ctx context.Context, method, path string, body any) (map[string]any, error) {
	if m.cfg.MusicURL == "" {
		return nil, fmt.Errorf("music url not set")
	}
	var payload io.Reader
	if body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			return nil, err
		}
		payload = bytes.NewReader(b)
	}
	req, err := http.NewRequestWithContext(ctx, method, m.cfg.MusicURL+path, payload)
	if err != nil {
		return nil, err
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := m.http.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, err
	}
	if resp.StatusCode >= 300 {
		return nil, fmt.Errorf("music status %d", resp.StatusCode)
	}
	if len(bytes.TrimSpace(raw)) == 0 {
		return nil, nil
	}
	var out map[string]any
	if err := json.Unmarshal(raw, &out); err != nil {
		return nil, err
	}
	return out, nil
}

func toolSuccess(text string) toolResult {
	return toolResult{Content: []toolText{{Type: "text", Text: text}}}
}

func toolFailure(text string) toolResult {
	return toolResult{Content: []toolText{{Type: "text", Text: text}}, IsError: true}
}

// redactEndpoint 只保留协议、主机和路径，去掉带令牌的查询串。
func redactEndpoint(raw string) string {
	u, err := url.Parse(raw)
	if err != nil {
		return "invalid"
	}
	return u.Scheme + "://" + u.Host + u.Path
}
