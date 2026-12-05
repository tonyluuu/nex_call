package main

import (
	"context"
	"log/slog"
	"os"
	ossignal "os/signal"
	"syscall"

	"nexcall/device/internal/agent"
	"nexcall/device/internal/announce"
	"nexcall/device/internal/config"
	"nexcall/device/internal/devstatus"
	"nexcall/device/internal/gpio"
	"nexcall/device/internal/rtc"
	"nexcall/device/internal/signal"
	"nexcall/device/internal/volume"
	"nexcall/device/internal/xiaozhi"
)

func runAgent(ctx context.Context, cfg *config.Config) error {
	sig, err := signal.New(signal.Config{
		ServerURL: cfg.ServerURL,
		DeviceID:  cfg.DeviceID,
		Secret:    cfg.DeviceSecret,
		CACert:    cfg.CACert,
	})
	if err != nil {
		return err
	}

	panel, err := gpio.Open(gpio.Config{
		Chip:        cfg.GPIOChip,
		ButtonLine:  cfg.ButtonLine,
		LEDLine:     cfg.LEDLine,
		LEDActiveLo: cfg.LEDActiveLo,
		LongPress:   cfg.LongPress,
	})
	if err != nil {
		return err
	}
	defer panel.Close()

	board := devstatus.New(cfg.DeviceStatusFile)
	go board.Run(ctx)

	opts := sessionOptions(cfg)
	var voice agent.Assistant
	if cfg.XiaozhiEnabled {
		client, err := xiaozhi.New(xiaozhi.Config{
			OTAURL:     cfg.XiaozhiOTAURL,
			StateDir:   cfg.XiaozhiStateDir,
			StatusFile: cfg.XiaozhiStatusFile,
		})
		if err != nil {
			return err
		}
		go client.Run(ctx)
		opts.Assistant = client
		voice = client
		slog.Info("xiaozhi enabled", "ota", cfg.XiaozhiOTAURL)
		if cfg.XiaozhiMCPEndpoint != "" && cfg.MusicURL != "" {
			go xiaozhi.NewMCP(xiaozhi.MCPConfig{
				Endpoint: cfg.XiaozhiMCPEndpoint,
				MusicURL: cfg.MusicURL,
				TestURL:  cfg.XiaozhiMCPTestURL,
				OnStatus: board.SetMCP,
			}).Run(ctx)
		}
	}
	join := func(url, token string) (agent.Media, error) {
		s, err := rtc.Join(url, token, opts)
		if err != nil {
			// rtc.Join 失败时返回的是 (*rtc.Session)(nil)，直接塞进 agent.Media 接口
			// 会变成"非 nil 的接口装着 nil 指针"，调用方判断 m != nil 会成立，
			// 随后 m.Close() 就在 nil 指针上崩了。这里显式返回 nil 接口。
			return nil, err
		}
		return s, nil
	}
	var openLocal func() (agent.LocalAudio, error)
	if voice != nil {
		openLocal = func() (agent.LocalAudio, error) {
			engine, err := rtc.OpenAssistantAudio(opts)
			if err != nil {
				return nil, err
			}
			return engine, nil
		}
	}
	var speaker agent.Announcer
	if cfg.MusicURL != "" {
		speaker = announce.New(cfg.MusicURL)
	}
	a := agent.New(agent.Config{
		DeviceID:       cfg.DeviceID,
		CallTarget:     cfg.CallTarget,
		Announce:       speaker,
		Assistant:      voice,
		XiaozhiControl: cfg.XiaozhiControlFile,
		OpenLocalAudio: openLocal,
		OnLink:         board.SetLink,
	}, sig, join, panel, volume.New(cfg.VolumeSink, cfg.VolumeSource))
	if cfg.CallStateFile != "" {
		writeCallState(cfg.CallStateFile, agent.Offline)
		a.OnState = func(s agent.State) { writeCallState(cfg.CallStateFile, s) }
	}

	go simulateButton(ctx, panel)

	slog.Info("device-agent starting", "server", cfg.ServerURL, "device", cfg.DeviceID)
	go sig.Run(ctx)
	a.Run(ctx, sig.Messages, panel.Presses())
	return ctx.Err()
}

// writeCallState 先写临时文件再改名，读取方不会读到写了一半的内容。
func writeCallState(path string, s agent.State) {
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, []byte(s.String()+"\n"), 0o644); err != nil {
		slog.Warn("write call state", "path", path, "err", err)
		return
	}
	if err := os.Rename(tmp, path); err != nil {
		slog.Warn("write call state", "path", path, "err", err)
	}
}

// simulateButton: SIGUSR1 等同短按（提醒网页用户，或在通话中切换静音）。
func simulateButton(ctx context.Context, panel *gpio.Panel) {
	ch := make(chan os.Signal, 1)
	ossignal.Notify(ch, syscall.SIGUSR1, syscall.SIGUSR2)
	defer ossignal.Stop(ch)
	for {
		select {
		case <-ctx.Done():
			return
		case s := <-ch:
			if s == syscall.SIGUSR1 {
				panel.Inject(gpio.Short)
			} else {
				panel.Inject(gpio.Long)
			}
		}
	}
}
