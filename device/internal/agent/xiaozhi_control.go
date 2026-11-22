package agent

import (
	"context"
	"encoding/json"
	"log/slog"
	"os"
	"time"
)

// afterXiaozhiControl 只给测试用，成功读到一次开关后调用。
var afterXiaozhiControl func()

type xiaozhiControlFile struct {
	Voice   *bool `json:"voice"`
	Restart int   `json:"restart"`
}

func readXiaozhiControl(path string) (voice bool, restart int, ok bool) {
	body, err := os.ReadFile(path)
	if err != nil {
		return false, 0, false
	}
	var raw xiaozhiControlFile
	if json.Unmarshal(body, &raw) != nil || raw.Voice == nil {
		return false, 0, false
	}
	if raw.Restart < 0 {
		raw.Restart = 0
	}
	return *raw.Voice, raw.Restart, true
}

func (a *Agent) watchXiaozhi(ctx context.Context) {
	if a.assistant == nil || a.cfg.XiaozhiControl == "" {
		return
	}
	ticker := time.NewTicker(xiaozhiPollEvery)
	defer ticker.Stop()
	a.post(xiaozhiPoll{})
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			a.post(xiaozhiPoll{})
		}
	}
}

func (a *Agent) applyXiaozhiControl() {
	if a.assistant == nil || a.cfg.XiaozhiControl == "" {
		return
	}
	voice, restart, ok := readXiaozhiControl(a.cfg.XiaozhiControl)
	if !ok {
		return
	}
	changed := voice != a.voiceOn
	a.voiceOn = voice
	first := !a.controlSeen
	if first {
		a.restartSeen = restart
		a.controlSeen = true
	}
	if first || changed {
		a.syncAssistant()
	}
	if !first && restart != a.restartSeen {
		a.restartSeen = restart
		slog.Info("xiaozhi control restart")
		a.assistant.Restart()
	}
	if afterXiaozhiControl != nil {
		afterXiaozhiControl()
	}
}
