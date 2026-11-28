// Package xiaozhi 是官方小智云的语音客户端。
// 识别、对话和合成都在云端。这里只做 OTA 绑定、WebSocket 协议 v1 和 Opus 收发。
package xiaozhi

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"math/rand/v2"
	"net/http"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/coder/websocket"
)

const (
	defaultPoll  = 5 * time.Second
	defaultRetry = time.Second
	maxRetry     = 30 * time.Second
	helloWait    = 10 * time.Second
)

var errUnauthorized = errors.New("xiaozhi unauthorized")

// Config 是小智客户端的配置。DeviceID、ClientID 为空时自动生成并写入 StateDir。
type Config struct {
	OTAURL       string
	StateDir     string
	StatusFile   string
	DeviceID     string
	ClientID     string
	PollInterval time.Duration
	Retry        time.Duration
}

// Client 保持到官方云的连接。房间空闲时由通话状态机 Resume，有人进房或播来电提示时 Pause。
// 采集和播放回调都不能阻塞。
type Client struct {
	cfg Config
	id  persisted

	paused   atomic.Bool
	uplinkOK atomic.Bool
	speaking atomic.Bool
	draining atomic.Bool

	capture chan []int16
	uplink  chan []byte
	kick    chan struct{}
	play    pcmQueue
	pending collector

	mu            sync.Mutex
	phase         string
	code          string
	message       string
	connected     bool
	lines         []Line
	logged        string
	creds         endpoint
	credsSet      bool
	loopCancel    context.CancelFunc
	restartWanted bool

	restart chan struct{}
}

func New(cfg Config) (*Client, error) {
	if cfg.OTAURL == "" {
		cfg.OTAURL = defaultOTA
	}
	if cfg.PollInterval <= 0 {
		cfg.PollInterval = defaultPoll
	}
	if cfg.Retry <= 0 {
		cfg.Retry = defaultRetry
	}
	id, err := loadIdentity(cfg)
	if err != nil {
		return nil, err
	}
	c := &Client{
		cfg:     cfg,
		id:      id,
		capture: make(chan []int16, 8),
		uplink:  make(chan []byte, 4),
		kick:    make(chan struct{}, 1),
		restart: make(chan struct{}, 1),
		lines:   loadDialogue(cfg.StateDir),
	}
	if id.WSURL != "" {
		c.creds = endpoint{URL: id.WSURL, Token: id.WSToken}
		c.credsSet = true
	}
	// 通话状态机在确认房间空闲之前不会 Resume。
	c.paused.Store(true)
	return c, nil
}

// AcceptCapture 为 true 时，通话音频线程可以把麦克风帧送进来。
func (c *Client) AcceptCapture() bool { return c.uplinkOK.Load() }

// PushCapture 拷贝一帧 48 kHz PCM。通道满了就丢，不能卡住音频线程。
func (c *Client) PushCapture(pcm []int16) {
	if !c.AcceptCapture() || len(pcm) == 0 {
		return
	}
	frame := make([]int16, len(pcm))
	copy(frame, pcm)
	select {
	case c.capture <- frame:
	default:
	}
}

// PullPlayback 填一帧 48 kHz 播放样本，不够的部分是静音。
func (c *Client) PullPlayback(out []int16) {
	if c.play.Pull(out) && c.draining.Load() {
		c.notify()
	}
}

// Pause 立刻停掉上行和播放，并让会话协程通知服务端中断。
func (c *Client) Pause() {
	if !c.paused.CompareAndSwap(false, true) {
		return
	}
	c.uplinkOK.Store(false)
	c.play.Clear()
	c.pending.Reset()
	c.notify()
}

// Resume 在房间重新空闲后恢复自动聆听。连接还没建立时，建好后会自己开始。
func (c *Client) Resume() {
	if !c.paused.CompareAndSwap(true, false) {
		return
	}
	c.mu.Lock()
	phase := c.phase
	c.mu.Unlock()
	if phase == PhasePaused || phase == "" {
		c.setPhase(PhaseConnecting, "", "")
	}
	c.notify()
}

func (c *Client) notify() {
	select {
	case c.kick <- struct{}{}:
	default:
	}
}

// Restart 立刻断开当前连接，Run 会马上重连，不等退避。语音开关和暂停状态保持不变。
func (c *Client) Restart() {
	c.mu.Lock()
	c.restartWanted = true
	cancel := c.loopCancel
	c.mu.Unlock()
	if cancel != nil {
		cancel()
	}
	c.setPhase(PhaseConnecting, "", "")
	select {
	case c.restart <- struct{}{}:
	default:
	}
}

func (c *Client) setLoopCancel(cancel context.CancelFunc) {
	c.mu.Lock()
	c.loopCancel = cancel
	c.mu.Unlock()
}

func (c *Client) restartPending() bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.restartWanted
}

func (c *Client) takeRestart() bool {
	c.mu.Lock()
	wanted := c.restartWanted
	c.restartWanted = false
	c.mu.Unlock()
	select {
	case <-c.restart:
	default:
	}
	return wanted
}

// Run 直到 ctx 结束。断线后退避重连；401 时丢掉缓存的地址，重新走 OTA。
func (c *Client) Run(ctx context.Context) {
	c.setPhase(PhaseStarting, "", "")
	go c.encodeLoop(ctx)
	backoff := c.cfg.Retry
	for {
		if ctx.Err() != nil {
			return
		}
		loopCtx, cancel := context.WithCancel(ctx)
		c.setLoopCancel(cancel)
		if c.restartPending() {
			cancel()
		}
		start := time.Now()
		err := c.runOnce(loopCtx)
		cancel()
		if ctx.Err() != nil {
			return
		}
		if c.takeRestart() {
			slog.Info("xiaozhi restart")
			backoff = c.cfg.Retry
			continue
		}
		if time.Since(start) > time.Minute {
			backoff = c.cfg.Retry
		}
		wait := backoff/2 + rand.N(backoff/2+1)
		slog.Warn("xiaozhi disconnected, retrying", "err", err, "in", wait.Round(time.Millisecond))
		select {
		case <-ctx.Done():
			return
		case <-c.restart:
			c.takeRestart()
			slog.Info("xiaozhi restart")
			backoff = c.cfg.Retry
			continue
		case <-time.After(wait):
		}
		backoff = min(backoff*2, maxRetry)
	}
}

func (c *Client) runOnce(ctx context.Context) error {
	if !c.credsSet {
		creds, err := c.otaLoop(ctx)
		if err != nil {
			return err
		}
		c.creds = creds
		c.credsSet = true
		if err := c.storeCreds(); err != nil {
			slog.Warn("xiaozhi save", "err", err)
		}
	}
	c.setPhase(PhaseConnecting, "", "")
	err := c.session(ctx)
	if errors.Is(err, errUnauthorized) {
		c.creds = endpoint{}
		c.credsSet = false
		_ = c.storeCreds()
	}
	return err
}

func (c *Client) otaLoop(ctx context.Context) (endpoint, error) {
	for {
		if ctx.Err() != nil {
			return endpoint{}, ctx.Err()
		}
		got, err := c.postOTA(ctx)
		if err != nil {
			slog.Warn("xiaozhi ota", "err", err)
			if !sleep(ctx, c.cfg.PollInterval) {
				return endpoint{}, ctx.Err()
			}
			continue
		}
		if got.Version > 1 {
			slog.Warn("xiaozhi server asked for a binary framing version other than 1; sending raw opus", "version", got.Version)
		}
		if got.Pending {
			c.noteCode(got.Code, got.Message)
			status, actErr := c.postActivate(ctx)
			if actErr != nil {
				slog.Warn("xiaozhi activate", "err", actErr)
			} else if status == http.StatusOK {
				continue
			}
			if !sleep(ctx, c.cfg.PollInterval) {
				return endpoint{}, ctx.Err()
			}
			continue
		}
		if got.URL == "" {
			slog.Warn("xiaozhi ota response has no websocket url")
			if !sleep(ctx, c.cfg.PollInterval) {
				return endpoint{}, ctx.Err()
			}
			continue
		}
		return got.endpoint, nil
	}
}

func (c *Client) noteCode(code, message string) {
	c.mu.Lock()
	fresh := code != "" && code != c.logged
	if fresh {
		c.logged = code
	}
	c.mu.Unlock()
	if fresh {
		slog.Info("xiaozhi activation", "code", code, "message", message)
	}
	c.setPhase(PhaseBinding, code, message)
}

func (c *Client) storeCreds() error {
	if c.cfg.StateDir == "" {
		return nil
	}
	p := c.id
	p.WSURL = c.creds.URL
	p.WSToken = c.creds.Token
	return savePersisted(identityPath(c.cfg.StateDir), p)
}

func sleep(ctx context.Context, d time.Duration) bool {
	timer := time.NewTimer(d)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return false
	case <-timer.C:
		return true
	}
}

type wsMsg struct {
	binary bool
	data   []byte
	err    error
}

func (c *Client) session(ctx context.Context) error {
	dialCtx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	header := http.Header{}
	header.Set("Protocol-Version", "1")
	header.Set("Device-Id", c.id.DeviceID)
	header.Set("Client-Id", c.id.ClientID)
	if auth := authorization(c.creds.Token); auth != "" {
		header.Set("Authorization", auth)
	}
	conn, resp, err := websocket.Dial(dialCtx, c.creds.URL, &websocket.DialOptions{HTTPHeader: header})
	if err != nil {
		if resp != nil && resp.StatusCode == http.StatusUnauthorized {
			return errUnauthorized
		}
		return err
	}
	conn.SetReadLimit(1 << 20)
	defer conn.CloseNow()

	c.drainUplink()
	if err := writeJSON(ctx, conn, helloMessage()); err != nil {
		return err
	}
	hello, err := readHello(ctx, conn)
	if err != nil {
		return err
	}
	c.setConnected(true)
	defer c.setConnected(false)

	link := &link{
		conn:      conn,
		sessionID: hello.sessionID,
		rate:      hello.sampleRate,
	}
	defer func() {
		c.uplinkOK.Store(false)
		c.speaking.Store(false)
		c.draining.Store(false)
		c.play.Clear()
		c.pending.Reset()
	}()

	if err := c.applyListen(ctx, link); err != nil {
		return err
	}

	sessCtx, sessCancel := context.WithCancel(ctx)
	defer sessCancel()
	reads := make(chan wsMsg, 8)
	go readLoop(sessCtx, conn, reads)

	for {
		select {
		case <-sessCtx.Done():
			return sessCtx.Err()
		case <-c.kick:
			if err := c.applyListen(sessCtx, link); err != nil {
				return err
			}
		case pkt := <-c.uplink:
			if !c.uplinkOK.Load() {
				continue
			}
			if err := writeBinary(sessCtx, conn, pkt); err != nil {
				return err
			}
		case msg := <-reads:
			if msg.err != nil {
				return msg.err
			}
			if err := c.onFrame(sessCtx, link, msg); err != nil {
				return err
			}
		}
	}
}

func readLoop(ctx context.Context, conn *websocket.Conn, out chan<- wsMsg) {
	for {
		typ, data, err := conn.Read(ctx)
		msg := wsMsg{binary: typ == websocket.MessageBinary, data: data, err: err}
		select {
		case out <- msg:
		case <-ctx.Done():
			return
		}
		if err != nil {
			return
		}
	}
}

type link struct {
	conn      *websocket.Conn
	sessionID string
	rate      int
	listening bool
	dec       *opusDecoder
}

type helloResult struct {
	sessionID  string
	sampleRate int
}

func readHello(ctx context.Context, conn *websocket.Conn) (helloResult, error) {
	wait, cancel := context.WithTimeout(ctx, helloWait)
	defer cancel()
	for {
		typ, data, err := conn.Read(wait)
		if err != nil {
			return helloResult{}, fmt.Errorf("xiaozhi hello: %w", err)
		}
		if typ != websocket.MessageText {
			continue
		}
		var m wire
		if json.Unmarshal(data, &m) != nil || m.Type != "hello" {
			continue
		}
		if m.Transport != "" && m.Transport != "websocket" {
			continue
		}
		rate := m.sampleRate()
		if rate == 0 {
			rate = 24000
		}
		return helloResult{sessionID: m.SessionID, sampleRate: rate}, nil
	}
}

// applyListen 按当前暂停、说话和播放缓冲决定要不要听。只在会话协程里调用。
func (c *Client) applyListen(ctx context.Context, link *link) error {
	if c.paused.Load() {
		wasActive := link.listening || c.speaking.Load()
		c.speaking.Store(false)
		c.draining.Store(false)
		c.uplinkOK.Store(false)
		c.play.Clear()
		c.pending.Reset()
		if wasActive {
			if err := writeJSON(ctx, link.conn, link.control("abort", "", "user_interruption")); err != nil {
				return err
			}
			if err := writeJSON(ctx, link.conn, link.control("listen", "stop", "")); err != nil {
				return err
			}
		}
		link.listening = false
		c.setPhase(PhasePaused, "", "")
		return nil
	}
	if c.speaking.Load() {
		return nil
	}
	if c.draining.Load() && c.play.Len() > 0 {
		return nil
	}
	c.draining.Store(false)
	if c.uplinkOK.Load() {
		return nil
	}
	if err := writeJSON(ctx, link.conn, link.control("listen", "start", "")); err != nil {
		return err
	}
	link.listening = true
	c.uplinkOK.Store(true)
	c.setPhase(PhaseListening, "", "")
	return nil
}

func (c *Client) onFrame(ctx context.Context, link *link, msg wsMsg) error {
	if msg.binary {
		if c.paused.Load() || !c.speaking.Load() {
			return nil
		}
		pcm, err := link.decode(msg.data)
		if err != nil {
			slog.Warn("xiaozhi decode", "err", err)
			return nil
		}
		rate := link.rate
		if rate <= 0 {
			rate = 24000
		}
		c.play.Write(Resample(pcm, rate, playRate))
		return nil
	}
	var m wire
	if err := json.Unmarshal(msg.data, &m); err != nil {
		slog.Warn("xiaozhi json", "err", err)
		return nil
	}
	switch m.Type {
	case "tts":
		return c.onTTS(ctx, link, m)
	case "stt":
		if m.Text != "" {
			slog.Info("xiaozhi heard", "text", m.Text)
			c.addLine("user", m.Text)
		}
	case "hello":
		if rate := m.sampleRate(); rate > 0 {
			link.rate = rate
		}
	default:
		slog.Debug("xiaozhi message", "type", m.Type)
	}
	return nil
}

func (c *Client) onTTS(ctx context.Context, link *link, m wire) error {
	if c.paused.Load() {
		return nil
	}
	switch m.State {
	case "start":
		if rate := m.sampleRate(); rate > 0 {
			link.rate = rate
		}
		c.speaking.Store(true)
		c.uplinkOK.Store(false)
		c.draining.Store(false)
		c.pending.Reset()
		c.play.Clear()
		// 服务端已经切到说话。本地先停上行，结束后再发一次 listen start。
		link.listening = false
		c.setPhase(PhaseSpeaking, "", "")
		slog.Info("xiaozhi speaking")
	case "sentence_start":
		if m.Text != "" {
			slog.Info("xiaozhi say", "text", m.Text)
			c.addLine("assistant", m.Text)
		}
	case "stop":
		c.speaking.Store(false)
		c.draining.Store(true)
		return c.applyListen(ctx, link)
	}
	return nil
}

func (link *link) decode(packet []byte) ([]int16, error) {
	rate := link.rate
	if rate <= 0 {
		rate = 24000
	}
	if link.dec == nil || link.dec.rate != rate {
		dec, err := newOpusDecoder(rate)
		if err != nil {
			return nil, err
		}
		link.dec = dec
	}
	return link.dec.Decode(packet)
}

func (c *Client) encodeLoop(ctx context.Context) {
	var enc *opusEncoder
	for {
		select {
		case <-ctx.Done():
			return
		case pcm := <-c.capture:
			if !c.uplinkOK.Load() {
				continue
			}
			frame := c.pending.Add(pcm)
			if frame == nil {
				continue
			}
			if enc == nil {
				var err error
				enc, err = newOpusEncoder()
				if err != nil {
					slog.Warn("xiaozhi encoder", "err", err)
					continue
				}
			}
			pkt, err := enc.Encode(frame)
			if err != nil {
				slog.Warn("xiaozhi encode", "err", err)
				continue
			}
			if len(pkt) == 0 {
				continue
			}
			select {
			case c.uplink <- pkt:
			case <-ctx.Done():
				return
			default:
			}
		}
	}
}

func (c *Client) drainUplink() {
	for {
		select {
		case <-c.uplink:
		default:
			return
		}
	}
}

func (c *Client) setPhase(phase, code, message string) {
	c.mu.Lock()
	same := c.phase == phase && c.code == code && c.message == message
	if !same {
		c.phase = phase
		c.code = code
		c.message = message
	}
	st := c.currentStatus()
	path := c.cfg.StatusFile
	c.mu.Unlock()
	if same {
		return
	}
	if err := writeStatus(path, st); err != nil {
		slog.Warn("xiaozhi status", "err", err)
	}
}

func (c *Client) addLine(role, text string) {
	text = strings.TrimSpace(text)
	if text == "" || (role != "user" && role != "assistant") || isToolLine(text) {
		return
	}
	c.mu.Lock()
	if n := len(c.lines); n > 0 && c.lines[n-1].Role == role && c.lines[n-1].Text == text {
		c.mu.Unlock()
		return
	}
	c.lines = append(c.lines, Line{Role: role, Text: text, Time: time.Now().UnixMilli()})
	if len(c.lines) > maxDialogueLines {
		c.lines = append([]Line(nil), c.lines[len(c.lines)-maxDialogueLines:]...)
	}
	st := c.currentStatus()
	lines := append([]Line(nil), c.lines...)
	path := c.cfg.StatusFile
	dir := c.cfg.StateDir
	c.mu.Unlock()
	if err := saveDialogue(dir, lines); err != nil {
		slog.Warn("xiaozhi dialogue", "err", err)
	}
	if err := writeStatus(path, st); err != nil {
		slog.Warn("xiaozhi status", "err", err)
	}
}

func (c *Client) currentStatus() Status {
	return Status{
		Phase:     c.phase,
		Connected: c.connected,
		Code:      c.code,
		Message:   c.message,
		Lines:     append([]Line(nil), c.lines...),
	}
}

func (c *Client) setConnected(v bool) {
	c.mu.Lock()
	if c.connected == v {
		c.mu.Unlock()
		return
	}
	c.connected = v
	st := c.currentStatus()
	path := c.cfg.StatusFile
	c.mu.Unlock()
	if err := writeStatus(path, st); err != nil {
		slog.Warn("xiaozhi status", "err", err)
	}
}

type wire struct {
	Type        string       `json:"type"`
	Version     int          `json:"version,omitempty"`
	Transport   string       `json:"transport,omitempty"`
	SessionID   string       `json:"session_id,omitempty"`
	State       string       `json:"state,omitempty"`
	Mode        string       `json:"mode,omitempty"`
	Reason      string       `json:"reason,omitempty"`
	Text        string       `json:"text,omitempty"`
	SampleRate  int          `json:"sample_rate,omitempty"`
	AudioParams *audioParams `json:"audio_params,omitempty"`
}

type audioParams struct {
	Format        string `json:"format"`
	SampleRate    int    `json:"sample_rate"`
	Channels      int    `json:"channels"`
	FrameDuration int    `json:"frame_duration"`
}

func (m wire) sampleRate() int {
	if m.SampleRate > 0 {
		return m.SampleRate
	}
	if m.AudioParams != nil {
		return m.AudioParams.SampleRate
	}
	return 0
}

func helloMessage() wire {
	return wire{
		Type:      "hello",
		Version:   1,
		Transport: "websocket",
		AudioParams: &audioParams{
			Format:        "opus",
			SampleRate:    uplinkRate,
			Channels:      1,
			FrameDuration: uplinkMs,
		},
	}
}

func (link *link) control(typ, state, reason string) wire {
	m := wire{SessionID: link.sessionID, Type: typ, State: state, Reason: reason}
	if typ == "listen" && state == "start" {
		m.Mode = "auto"
	}
	return m
}

func writeJSON(ctx context.Context, conn *websocket.Conn, v any) error {
	body, err := json.Marshal(v)
	if err != nil {
		return err
	}
	return writeFrame(ctx, conn, websocket.MessageText, body)
}

func writeBinary(ctx context.Context, conn *websocket.Conn, payload []byte) error {
	return writeFrame(ctx, conn, websocket.MessageBinary, payload)
}

func writeFrame(ctx context.Context, conn *websocket.Conn, kind websocket.MessageType, payload []byte) error {
	wctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	return conn.Write(wctx, kind, payload)
}
