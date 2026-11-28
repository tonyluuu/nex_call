// Package devstatus 把信令、通话房间和 MCP 的连接状态写成 JSON，给音乐页显示。
package devstatus

import (
	"context"
	"encoding/json"
	"log/slog"
	"os"
	"path/filepath"
	"sync"
	"time"
)

const (
	RoomNone    = "none"
	RoomJoining = "joining"
	RoomJoined  = "joined"

	MCPOff        = "off"
	MCPConnecting = "connecting"
	MCPConnected  = "connected"
)

// refreshEvery 是没有变化时重写文件的间隔，读的一方据 updated 判断 device-agent 是否还活着。
var refreshEvery = 10 * time.Second

type snapshot struct {
	Signal  bool   `json:"signal"`
	Room    string `json:"room"`
	MCP     string `json:"mcp"`
	Updated int64  `json:"updated"`
}

type Board struct {
	path string
	mu   sync.Mutex
	cur  snapshot
}

// New 返回初始状态：信令未连、未进房、MCP 未配置。path 为空时只记在内存里。
func New(path string) *Board {
	return &Board{path: path, cur: snapshot{Room: RoomNone, MCP: MCPOff}}
}

// SetLink 由呼叫状态机在信令或房间状态变化时调用。
func (b *Board) SetLink(signal bool, room string) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.cur.Signal == signal && b.cur.Room == room {
		return
	}
	b.cur.Signal, b.cur.Room = signal, room
	b.writeLocked()
}

func (b *Board) SetMCP(state string) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.cur.MCP == state {
		return
	}
	b.cur.MCP = state
	b.writeLocked()
}

// Run 立即写一次，之后定时刷新时间戳，直到 ctx 结束。
func (b *Board) Run(ctx context.Context) {
	b.refresh()
	t := time.NewTicker(refreshEvery)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			b.refresh()
		}
	}
}

func (b *Board) refresh() {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.writeLocked()
}

func (b *Board) writeLocked() {
	b.cur.Updated = time.Now().UnixMilli()
	if b.path == "" {
		return
	}
	body, err := json.Marshal(b.cur)
	if err != nil {
		return
	}
	if err := os.MkdirAll(filepath.Dir(b.path), 0o755); err != nil {
		slog.Warn("device status", "err", err)
		return
	}
	tmp := b.path + ".tmp"
	if err := os.WriteFile(tmp, append(body, '\n'), 0o644); err != nil {
		slog.Warn("device status", "err", err)
		return
	}
	if err := os.Rename(tmp, b.path); err != nil {
		slog.Warn("device status", "err", err)
	}
}
