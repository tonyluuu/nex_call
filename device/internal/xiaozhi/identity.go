package xiaozhi

import (
	"crypto/rand"
	"encoding/json"
	"fmt"
	"net"
	"os"
	"path/filepath"
)

type persisted struct {
	DeviceID string `json:"device_id"`
	ClientID string `json:"client_id"`
	WSURL    string `json:"websocket_url,omitempty"`
	WSToken  string `json:"websocket_token,omitempty"`
}

func identityPath(dir string) string {
	return filepath.Join(dir, "xiaozhi.json")
}

// loadIdentity 第一次生成 MAC 和 UUID 后写进 state 目录，之后一直用同一份。
// 绑定是按这对身份做的，网卡变化不能把设备变成一台新的。
func loadIdentity(cfg Config) (persisted, error) {
	var p persisted
	path := ""
	if cfg.StateDir != "" {
		if err := os.MkdirAll(cfg.StateDir, 0o700); err != nil {
			return p, fmt.Errorf("xiaozhi state dir: %w", err)
		}
		path = identityPath(cfg.StateDir)
		b, err := os.ReadFile(path)
		switch {
		case err == nil:
			if err := json.Unmarshal(b, &p); err != nil {
				return p, fmt.Errorf("xiaozhi state: %w", err)
			}
		case !os.IsNotExist(err):
			return p, err
		}
	}
	if cfg.DeviceID != "" {
		p.DeviceID = cfg.DeviceID
	}
	if cfg.ClientID != "" {
		p.ClientID = cfg.ClientID
	}
	if p.DeviceID == "" {
		p.DeviceID = detectMAC()
	}
	if p.DeviceID == "" {
		p.DeviceID = randomMAC()
	}
	if p.ClientID == "" {
		p.ClientID = newUUID()
	}
	if path != "" {
		if err := savePersisted(path, p); err != nil {
			return p, err
		}
	}
	return p, nil
}

func savePersisted(path string, p persisted) error {
	body, err := json.MarshalIndent(p, "", "  ")
	if err != nil {
		return err
	}
	body = append(body, '\n')
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, body, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}

func detectMAC() string {
	ifaces, err := net.Interfaces()
	if err != nil {
		return ""
	}
	fallback := ""
	for _, ifc := range ifaces {
		if len(ifc.HardwareAddr) != 6 || ifc.Flags&net.FlagLoopback != 0 {
			continue
		}
		mac := formatMAC(ifc.HardwareAddr)
		if mac == "00:00:00:00:00:00" {
			continue
		}
		if ifc.Flags&net.FlagUp != 0 {
			return mac
		}
		if fallback == "" {
			fallback = mac
		}
	}
	return fallback
}

func formatMAC(b []byte) string {
	return fmt.Sprintf("%02x:%02x:%02x:%02x:%02x:%02x", b[0], b[1], b[2], b[3], b[4], b[5])
}

func randomMAC() string {
	var b [6]byte
	_, _ = rand.Read(b[:])
	b[0] = (b[0] | 0x02) & 0xfe
	return formatMAC(b[:])
}

func newUUID() string {
	var b [16]byte
	_, _ = rand.Read(b[:])
	b[6] = (b[6] & 0x0f) | 0x40
	b[8] = (b[8] & 0x3f) | 0x80
	return fmt.Sprintf("%x-%x-%x-%x-%x", b[0:4], b[4:6], b[6:8], b[8:10], b[10:16])
}
