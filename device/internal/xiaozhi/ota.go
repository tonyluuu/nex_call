package xiaozhi

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"
)

const (
	defaultOTA = "https://api.tenclass.net/xiaozhi/ota/"
	userAgent  = "nexcall-orangepi/1.0.0"
)

type endpoint struct {
	URL   string
	Token string
}

type otaResult struct {
	endpoint
	// version 是二进制音频封装版本。1 是裸 Opus。
	Version int
	Code    string
	Message string
	// Pending 为 true 时还不能连 WebSocket，要等用户在 xiaozhi.me 填验证码。
	Pending bool
}

func activateURL(ota string) string {
	return strings.TrimRight(ota, "/") + "/activate"
}

func authorization(token string) string {
	token = strings.TrimSpace(token)
	if token == "" {
		return ""
	}
	if strings.Contains(token, " ") {
		return token
	}
	return "Bearer " + token
}

type otaResponse struct {
	Websocket struct {
		URL     string `json:"url"`
		Token   string `json:"token"`
		Version int    `json:"version"`
	} `json:"websocket"`
	Activation struct {
		Code      string `json:"code"`
		Message   string `json:"message"`
		Challenge string `json:"challenge"`
	} `json:"activation"`
}

func (c *Client) postOTA(ctx context.Context) (otaResult, error) {
	body, err := json.Marshal(otaBody(c.id))
	if err != nil {
		return otaResult{}, err
	}
	reqCtx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(reqCtx, http.MethodPost, c.cfg.OTAURL, bytes.NewReader(body))
	if err != nil {
		return otaResult{}, err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Device-Id", c.id.DeviceID)
	req.Header.Set("Client-Id", c.id.ClientID)
	req.Header.Set("User-Agent", userAgent)
	req.Header.Set("Accept-Language", "zh-CN")
	req.Header.Set("Activation-Version", "1")

	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return otaResult{}, err
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return otaResult{}, err
	}
	if resp.StatusCode != http.StatusOK {
		return otaResult{}, fmt.Errorf("ota http %d", resp.StatusCode)
	}
	var parsed otaResponse
	if err := json.Unmarshal(raw, &parsed); err != nil {
		return otaResult{}, err
	}
	out := otaResult{
		endpoint: endpoint{URL: parsed.Websocket.URL, Token: parsed.Websocket.Token},
		Version:  parsed.Websocket.Version,
		Code:     parsed.Activation.Code,
		Message:  parsed.Activation.Message,
		Pending:  parsed.Activation.Code != "" || parsed.Activation.Challenge != "",
	}
	return out, nil
}

func otaBody(id persisted) map[string]any {
	return map[string]any{
		"version":     2,
		"language":    "zh-CN",
		"mac_address": id.DeviceID,
		"uuid":        id.ClientID,
		"application": map[string]string{
			"name":    "nexcall",
			"version": "1.0.0",
		},
		"board": map[string]string{
			"type": "nexcall-orangepi",
			"name": "nexcall",
			"mac":  id.DeviceID,
		},
	}
}

// postActivate 用 v1：没有序列号，请求体是空对象。200 表示已经绑定。
func (c *Client) postActivate(ctx context.Context) (int, error) {
	reqCtx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(reqCtx, http.MethodPost, activateURL(c.cfg.OTAURL), strings.NewReader("{}"))
	if err != nil {
		return 0, err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Device-Id", c.id.DeviceID)
	req.Header.Set("Client-Id", c.id.ClientID)
	req.Header.Set("User-Agent", userAgent)
	req.Header.Set("Accept-Language", "zh-CN")
	req.Header.Set("Activation-Version", "1")

	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return 0, err
	}
	defer resp.Body.Close()
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 1<<20))
	return resp.StatusCode, nil
}
