package app

import (
	"crypto/rand"
	"encoding/base64"
	"path/filepath"
	"strings"

	"db-g/locales"
)

// DefaultMCPPort 是 MCP server 的固定端口；设置页可改，但客户端配置要同步。
const DefaultMCPPort = 17831

// MCPPrefs 是只读 MCP server 的配置。Token 只在内存里明文，落盘走 Vault 加密。
type MCPPrefs struct {
	Enabled  bool     `json:"enabled"`
	Port     int      `json:"port"`
	Allow    []string `json:"allow,omitempty"`
	TokenEnc string   `json:"tokenEnc,omitempty"`
	Token    string   `json:"-"`
}

// DefaultMCPPrefs 返回默认配置：关闭，固定端口，允许列表为空（空 = 全部拒绝）。
func DefaultMCPPrefs() MCPPrefs {
	return MCPPrefs{Port: DefaultMCPPort}
}

// NormalizeMCPPrefs 修正端口与允许列表；不会生成令牌。
func NormalizeMCPPrefs(p MCPPrefs) MCPPrefs {
	if p.Port < 1024 || p.Port > 65535 {
		p.Port = DefaultMCPPort
	}
	seen := make(map[string]bool, len(p.Allow))
	out := p.Allow[:0]
	for _, id := range p.Allow {
		id = strings.TrimSpace(id)
		if id == "" || seen[id] {
			continue
		}
		seen[id] = true
		out = append(out, id)
	}
	p.Allow = out
	return p
}

// DefaultMCPPrefsPath 返回 mcp.json 路径。
func DefaultMCPPrefsPath() string {
	return filepath.Join(AppConfigDir(), "mcp.json")
}

// LoadMCPPrefs 读取配置；文件不存在返回默认值。第二个返回值是需要展示的警告。
func LoadMCPPrefs(path string, vault *Vault) (MCPPrefs, string) {
	prefs := DefaultMCPPrefs()
	if strings.TrimSpace(path) == "" {
		return prefs, ""
	}
	found, err := loadJSONFile(path, &prefs)
	if err != nil {
		if !found {
			return prefs, locales.AppMCPReadFailed(err.Error())
		}
		return DefaultMCPPrefs(), locales.AppMCPCorrupt(err.Error())
	}
	if !found {
		return prefs, ""
	}
	prefs = NormalizeMCPPrefs(prefs)
	if prefs.TokenEnc != "" {
		token, err := vault.Decrypt(prefs.TokenEnc)
		if err != nil {
			return prefs, locales.AppMCPTokenDecryptFailed(err.Error())
		}
		prefs.Token = token
	}
	return prefs, ""
}

// SaveMCPPrefs 保存配置；Token 用 Vault 加密后写盘。
func SaveMCPPrefs(path string, vault *Vault, prefs MCPPrefs) error {
	prefs = NormalizeMCPPrefs(prefs)
	if prefs.Token != "" {
		enc, err := vault.Encrypt(prefs.Token)
		if err != nil {
			return err
		}
		prefs.TokenEnc = enc
	}
	// Token 为空且已有密文时保留原密文（例如只改端口/允许列表）。
	return saveJSONFile(path, prefs, 0o700)
}

// NewMCPToken 生成 32 字节随机令牌。
func NewMCPToken() (string, error) {
	raw := make([]byte, 32)
	if _, err := rand.Read(raw); err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(raw), nil
}

// EnsureMCPToken 在令牌为空时生成并加密，返回是否生成了新令牌。
func EnsureMCPToken(prefs *MCPPrefs, vault *Vault) (bool, error) {
	if strings.TrimSpace(prefs.Token) != "" {
		return false, nil
	}
	token, err := NewMCPToken()
	if err != nil {
		return false, err
	}
	enc, err := vault.Encrypt(token)
	if err != nil {
		return false, err
	}
	prefs.Token = token
	prefs.TokenEnc = enc
	return true, nil
}
