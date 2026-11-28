package xiaozhi

import (
	"encoding/json"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
)

// 音乐页和日志都读这个文件。phase 用固定英文，页面再翻译。
const (
	PhaseStarting   = "starting"
	PhaseBinding    = "binding"
	PhaseConnecting = "connecting"
	PhaseListening  = "listening"
	PhaseSpeaking   = "speaking"
	PhasePaused     = "paused"
)

const maxDialogueLines = 100

type Line struct {
	Role string `json:"role"`
	Text string `json:"text"`
	Time int64  `json:"time,omitempty"`
}

type Status struct {
	Phase string `json:"phase"`
	// Connected 为 true 表示和小智云的语音会话已握手成功。
	Connected bool   `json:"connected"`
	Code      string `json:"code,omitempty"`
	Message   string `json:"message,omitempty"`
	Lines     []Line `json:"lines,omitempty"`
}

func writeStatus(path string, st Status) error {
	if path == "" {
		return nil
	}
	body, err := json.Marshal(st)
	if err != nil {
		return err
	}
	body = append(body, '\n')
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, body, 0o644); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}

func dialoguePath(dir string) string {
	return filepath.Join(dir, "xiaozhi-dialogue.json")
}

// loadDialogue 读回最近的对话。文件没有或损坏时从空记录开始，不阻止连接。
func loadDialogue(dir string) []Line {
	if dir == "" {
		return nil
	}
	body, err := os.ReadFile(dialoguePath(dir))
	if err != nil {
		if !os.IsNotExist(err) {
			slog.Warn("xiaozhi dialogue", "err", err)
		}
		return nil
	}
	var lines []Line
	if err := json.Unmarshal(body, &lines); err != nil {
		slog.Warn("xiaozhi dialogue", "err", err)
		return nil
	}
	cleaned := normalizeLines(lines)
	if !sameLines(lines, cleaned) {
		if err := saveDialogue(dir, cleaned); err != nil {
			slog.Warn("xiaozhi dialogue", "err", err)
		}
	}
	return cleaned
}

func saveDialogue(dir string, lines []Line) error {
	if dir == "" {
		return nil
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	body, err := json.Marshal(lines)
	if err != nil {
		return err
	}
	body = append(body, '\n')
	path := dialoguePath(dir)
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, body, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}

func normalizeLines(lines []Line) []Line {
	out := make([]Line, 0, len(lines))
	for _, line := range lines {
		line.Text = strings.TrimSpace(line.Text)
		if line.Text == "" || (line.Role != "user" && line.Role != "assistant") || isToolLine(line.Text) {
			continue
		}
		out = append(out, line)
	}
	if len(out) > maxDialogueLines {
		out = append([]Line(nil), out[len(out)-maxDialogueLines:]...)
	}
	return out
}

// isToolLine 识别云端塞进句子里的工具调用。这类文字没有被说出来。
func isToolLine(text string) bool {
	text = strings.TrimSpace(text)
	if text == "" {
		return false
	}
	if strings.HasPrefix(text, "%") {
		return true
	}
	open := strings.IndexByte(text, '(')
	if open <= 0 || !strings.HasSuffix(text, ")") || !strings.Contains(text, "{") {
		return false
	}
	name := strings.TrimSpace(text[:open])
	if name == "" {
		return false
	}
	for _, r := range name {
		if r != '_' && (r < '0' || r > '9') && (r < 'A' || r > 'Z') && (r < 'a' || r > 'z') {
			return false
		}
	}
	return true
}

func sameLines(a, b []Line) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i].Role != b[i].Role || a[i].Text != b[i].Text || a[i].Time != b[i].Time {
			return false
		}
	}
	return true
}
