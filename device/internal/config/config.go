// Package config 从环境变量和命令行参数加载 device-agent 配置，命令行优先。
package config

import (
	"flag"
	"fmt"
	"os"
	"strconv"
	"strings"
	"time"
)

type Config struct {
	// 业务服务地址，例如 https://203.0.113.10
	ServerURL    string
	DeviceID     string
	DeviceSecret string
	// CACert 为自签名证书兜底时固定信任的证书文件；为空则使用系统根证书
	CACert string

	// CallTarget 短按提醒的 Web 用户名，空表示提醒所有在线用户
	CallTarget string
	// CallStateFile 写出 offline / idle / active，供音乐播放器等本机程序读取；空表示不写
	CallStateFile string
	// DeviceStatusFile 写出信令、房间和 MCP 的连接状态，音乐页的状态栏读取；空表示不写
	DeviceStatusFile string
	// MusicURL 本机音乐服务，接通前用来播放来电提示；空表示不提示
	MusicURL string

	AudioBackend   string
	CaptureDevice  string
	PlaybackDevice string
	AudioPeriodMs  int
	Bitrate        int
	PacketLossPerc int
	DTX            bool
	JitterTargetMs int
	JitterMaxMs    int
	PlaybackGain   float64
	StatsInterval  time.Duration
	// ConnectTimeout 等待 LiveKit ICE 连通的上限。跨公网时 STUN 探测出的 srflx
	// 候选要几秒才冒出来，5 秒（SDK 默认）容易在进房阶段就超时。
	ConnectTimeout time.Duration
	// VolumeSink / VolumeSource 手动指定要调节的设备名（子串）。空则从默认设备沿 master 链找到硬件设备。
	VolumeSink   string
	VolumeSource string

	GPIOChip    string
	ButtonLine  int
	LEDLine     int
	LEDActiveLo bool
	LongPress   time.Duration

	LogLevel string

	// 直连模式（调试用）：跳过业务服务，直接用 Token 进房
	LiveKitURL string
	Token      string
	TestTone   bool

	// XiaozhiEnabled 为 true 时，房间空闲就连接官方小智云。
	XiaozhiEnabled     bool
	XiaozhiOTAURL      string
	XiaozhiStateDir    string
	XiaozhiStatusFile  string
	XiaozhiControlFile string
	// XiaozhiMCPEndpoint 是控制台「MCP 接入点」的地址，带访问令牌。空为不注册工具。
	XiaozhiMCPEndpoint string
	XiaozhiMCPTestURL  string
}

func env(key, def string) string {
	if v, ok := os.LookupEnv(key); ok {
		return v
	}
	return def
}

func envInt(key string, def int) int {
	if v, ok := os.LookupEnv(key); ok {
		if n, err := strconv.Atoi(strings.TrimSpace(v)); err == nil {
			return n
		}
	}
	return def
}

func envBool(key string, def bool) bool {
	if v, ok := os.LookupEnv(key); ok {
		if b, err := strconv.ParseBool(strings.TrimSpace(v)); err == nil {
			return b
		}
	}
	return def
}

func envFloat(key string, def float64) float64 {
	if v, ok := os.LookupEnv(key); ok {
		if f, err := strconv.ParseFloat(strings.TrimSpace(v), 64); err == nil {
			return f
		}
	}
	return def
}

func envDuration(key string, def time.Duration) time.Duration {
	if v, ok := os.LookupEnv(key); ok {
		if d, err := time.ParseDuration(strings.TrimSpace(v)); err == nil {
			return d
		}
	}
	return def
}

func Load(args []string) (*Config, error) {
	c := &Config{}
	fs := flag.NewFlagSet("device-agent", flag.ContinueOnError)

	fs.StringVar(&c.ServerURL, "server", env("SERVER_URL", ""), "call-server 地址，如 https://203.0.113.10 [SERVER_URL]")
	fs.StringVar(&c.DeviceID, "device-id", env("DEVICE_ID", ""), "设备 ID [DEVICE_ID]")
	fs.StringVar(&c.DeviceSecret, "device-secret", env("DEVICE_SECRET", ""), "设备密钥 [DEVICE_SECRET]")
	fs.StringVar(&c.CACert, "ca-cert", env("CA_CERT", ""), "固定信任的服务端证书（自签名时使用）[CA_CERT]")

	fs.StringVar(&c.CallTarget, "call-target", env("CALL_TARGET", ""), "短按提醒的 Web 用户，空为全部在线用户 [CALL_TARGET]")

	fs.StringVar(&c.CallStateFile, "call-state-file", env("CALL_STATE_FILE", "/run/nexcall/call-state"), "通话状态文件，空为不写 [CALL_STATE_FILE]")
	fs.StringVar(&c.DeviceStatusFile, "device-status-file", env("DEVICE_STATUS_FILE", "/run/nexcall/device-status"), "连接状态文件，音乐页读取，空为不写 [DEVICE_STATUS_FILE]")
	fs.StringVar(&c.MusicURL, "music-url", env("MUSIC_URL", "http://127.0.0.1:8090"), "本机音乐服务，接通前播放来电提示；空为不提示 [MUSIC_URL]")

	fs.StringVar(&c.AudioBackend, "audio-backend", env("AUDIO_BACKEND", "auto"), "auto|pulseaudio|alsa|null [AUDIO_BACKEND]")
	fs.StringVar(&c.CaptureDevice, "capture-device", env("CAPTURE_DEVICE", ""), "采集设备名子串，空为默认 [CAPTURE_DEVICE]")
	fs.StringVar(&c.PlaybackDevice, "playback-device", env("PLAYBACK_DEVICE", ""), "播放设备名子串，空为默认 [PLAYBACK_DEVICE]")
	fs.IntVar(&c.AudioPeriodMs, "audio-period-ms", envInt("AUDIO_PERIOD_MS", 10), "声卡缓冲周期 [AUDIO_PERIOD_MS]")
	fs.IntVar(&c.Bitrate, "bitrate", envInt("OPUS_BITRATE", 24000), "Opus 码率 bps [OPUS_BITRATE]")
	fs.IntVar(&c.PacketLossPerc, "packet-loss-perc", envInt("OPUS_PACKET_LOSS_PERC", 10), "预期丢包率，影响 FEC 冗余量 [OPUS_PACKET_LOSS_PERC]")
	fs.BoolVar(&c.DTX, "dtx", envBool("OPUS_DTX", true), "静音不发包 [OPUS_DTX]")
	fs.IntVar(&c.JitterTargetMs, "jitter-target-ms", envInt("JITTER_TARGET_MS", 60), "抖动缓冲起播深度 [JITTER_TARGET_MS]")
	fs.IntVar(&c.JitterMaxMs, "jitter-max-ms", envInt("JITTER_MAX_MS", 300), "抖动缓冲上限 [JITTER_MAX_MS]")
	fs.Float64Var(&c.PlaybackGain, "playback-gain", envFloat("PLAYBACK_GAIN", 1), "通话播放增益倍数，1 为原样，2 约 +6dB [PLAYBACK_GAIN]")
	fs.DurationVar(&c.StatsInterval, "stats-interval", envDuration("STATS_INTERVAL", 10*time.Second), "通话统计日志间隔 [STATS_INTERVAL]")
	fs.DurationVar(&c.ConnectTimeout, "connect-timeout", envDuration("CONNECT_TIMEOUT", 20*time.Second), "进房时等待 ICE 连通的上限 [CONNECT_TIMEOUT]")
	fs.StringVar(&c.VolumeSink, "volume-sink", env("VOLUME_SINK", ""), "喇叭音量对应的 sink 名子串，空则自动找硬件设备 [VOLUME_SINK]")
	fs.StringVar(&c.VolumeSource, "volume-source", env("VOLUME_SOURCE", ""), "麦克风音量对应的 source 名子串，空则自动找硬件设备 [VOLUME_SOURCE]")

	fs.StringVar(&c.GPIOChip, "gpio-chip", env("GPIO_CHIP", "gpiochip0"), "GPIO 控制器 [GPIO_CHIP]")
	fs.IntVar(&c.ButtonLine, "button-line", envInt("BUTTON_LINE", -1), "按键 GPIO 线号，-1 禁用 [BUTTON_LINE]")
	fs.IntVar(&c.LEDLine, "led-line", envInt("LED_LINE", -1), "LED GPIO 线号，-1 禁用 [LED_LINE]")
	fs.BoolVar(&c.LEDActiveLo, "led-active-low", envBool("LED_ACTIVE_LOW", false), "LED 低电平点亮 [LED_ACTIVE_LOW]")
	fs.DurationVar(&c.LongPress, "long-press", envDuration("LONG_PRESS", 1500*time.Millisecond), "长按判定时长 [LONG_PRESS]")

	fs.StringVar(&c.LogLevel, "log-level", env("LOG_LEVEL", "info"), "debug|info|warn|error [LOG_LEVEL]")

	fs.StringVar(&c.LiveKitURL, "livekit-url", env("LIVEKIT_URL", ""), "直连模式：LiveKit 地址 wss://IP")
	fs.StringVar(&c.Token, "token", env("LIVEKIT_TOKEN", ""), "直连模式：LiveKit Token")
	fs.BoolVar(&c.TestTone, "test-tone", envBool("TEST_TONE", false), "用 440Hz 测试音代替麦克风 [TEST_TONE]")

	fs.BoolVar(&c.XiaozhiEnabled, "xiaozhi", envBool("XIAOZHI_ENABLED", false), "房间空闲时连接官方小智云 [XIAOZHI_ENABLED]")
	fs.StringVar(&c.XiaozhiOTAURL, "xiaozhi-ota-url", env("XIAOZHI_OTA_URL", "https://api.tenclass.net/xiaozhi/ota/"), "小智 OTA 地址 [XIAOZHI_OTA_URL]")
	fs.StringVar(&c.XiaozhiStateDir, "xiaozhi-state-dir", env("XIAOZHI_STATE_DIR", "/var/lib/nexcall"), "小智身份和令牌目录 [XIAOZHI_STATE_DIR]")
	fs.StringVar(&c.XiaozhiStatusFile, "xiaozhi-status-file", env("XIAOZHI_STATUS_FILE", "/run/nexcall/xiaozhi-status"), "小智状态文件，音乐页读取 [XIAOZHI_STATUS_FILE]")
	fs.StringVar(&c.XiaozhiControlFile, "xiaozhi-control-file", env("XIAOZHI_CONTROL_FILE", "/run/nexcall/xiaozhi-control"), "音乐页写入的小智语音开关 [XIAOZHI_CONTROL_FILE]")
	fs.StringVar(&c.XiaozhiMCPEndpoint, "xiaozhi-mcp-endpoint", env("XIAOZHI_MCP_ENDPOINT", ""), "小智控制台的 MCP 接入点，空为不注册工具 [XIAOZHI_MCP_ENDPOINT]")
	fs.StringVar(&c.XiaozhiMCPTestURL, "xiaozhi-mcp-test-url", env("XIAOZHI_MCP_TEST_URL", ""), "play_test_music 播放的 MP3 地址 [XIAOZHI_MCP_TEST_URL]")

	if err := fs.Parse(args); err != nil {
		return nil, err
	}
	if c.PlaybackGain <= 0 || c.PlaybackGain > 8 {
		return nil, fmt.Errorf("PLAYBACK_GAIN 需在 0 到 8 之间，当前 %v", c.PlaybackGain)
	}

	if c.Token != "" {
		if c.LiveKitURL == "" {
			return nil, fmt.Errorf("直连模式需要 -livekit-url")
		}
		return c, nil
	}
	if c.ServerURL == "" || c.DeviceID == "" || c.DeviceSecret == "" {
		return nil, fmt.Errorf("需要 SERVER_URL、DEVICE_ID、DEVICE_SECRET（或使用 -token 直连模式）")
	}
	c.ServerURL = strings.TrimRight(c.ServerURL, "/")
	return c, nil
}
