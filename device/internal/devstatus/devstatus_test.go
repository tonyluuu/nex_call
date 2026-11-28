package devstatus

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func readSnap(t *testing.T, path string) snapshot {
	t.Helper()
	body, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var s snapshot
	if err := json.Unmarshal(body, &s); err != nil {
		t.Fatal(err)
	}
	return s
}

func TestBoardWritesChanges(t *testing.T) {
	path := filepath.Join(t.TempDir(), "run", "device-status")
	b := New(path)
	b.SetLink(true, RoomJoining)
	s := readSnap(t, path)
	if !s.Signal || s.Room != RoomJoining || s.MCP != MCPOff || s.Updated == 0 {
		t.Fatalf("%+v", s)
	}
	b.SetMCP(MCPConnected)
	b.SetLink(true, RoomJoined)
	s = readSnap(t, path)
	if s.Room != RoomJoined || s.MCP != MCPConnected {
		t.Fatalf("%+v", s)
	}
	if info, _ := os.Stat(path); info.Mode().Perm() != 0o644 {
		t.Fatalf("mode %v", info.Mode())
	}
}

func TestBoardSkipsSameState(t *testing.T) {
	path := filepath.Join(t.TempDir(), "device-status")
	b := New(path)
	b.SetLink(false, RoomNone)
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatal("unchanged state should not write")
	}
}

func TestBoardRefreshesTimestamp(t *testing.T) {
	prev := refreshEvery
	refreshEvery = 20 * time.Millisecond
	t.Cleanup(func() { refreshEvery = prev })

	path := filepath.Join(t.TempDir(), "device-status")
	b := New(path)
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { b.Run(ctx); close(done) }()
	t.Cleanup(func() { cancel(); <-done })

	deadline := time.Now().Add(2 * time.Second)
	for {
		if _, err := os.Stat(path); err == nil {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("Run did not write")
		}
		time.Sleep(5 * time.Millisecond)
	}
	first := readSnap(t, path).Updated
	for time.Now().Before(deadline) {
		if s := readSnap(t, path); s.Updated > first {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatal("timestamp was not refreshed")
}
