package app

import (
	"bytes"
	"crypto/aes"
	"crypto/cipher"
	"crypto/pbkdf2"
	"crypto/rand"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"time"

	"db-g/locales"
)

// dbgBundle 文件格式（二进制）：
//
//	magic[8] "DBGPROF\x00" | version[1] | salt[16] | nonce[12] | AES-GCM(JSON)
//
// 密钥由口令经 PBKDF2-HMAC-SHA256 派生；AAD 绑定 magic+version，防止旧版本被误读。
var bundleMagic = [8]byte{'D', 'B', 'G', 'P', 'R', 'O', 'F', 0}

const (
	bundleVersion byte = 1
	bundleSaltLen      = 16
	bundleIter         = 600_000
	bundleKeyLen       = 32
)

// BundleFileName 返回按导出时刻命名的 DB-G 文件名，例如 20261129_001346.dbg。
func BundleFileName(t time.Time) string {
	return t.Format("20060102_150405") + ".dbg"
}

// ProfileBundle 是连接档案导出文件里的明文内容。
type ProfileBundle struct {
	Version    int           `json:"version"`
	ExportedAt int64         `json:"exportedAt"`
	Conns      []ConnProfile `json:"conns"`
}

// ExportProfiles 用口令加密全部连接档案（含密码）写成二进制 .dbg 文件；文件 0600。
func ExportProfiles(path string, conns []ConnProfile, passphrase string) (int, error) {
	if passphrase == "" {
		return 0, errors.New(locales.BundlePassEmpty())
	}
	out := ProfileBundle{Version: 1, ExportedAt: time.Now().UnixMilli()}
	for _, c := range conns {
		// 文件夹不随档案导出；导入后统一落在根级，避免指向不存在的文件夹。
		c.FolderID = ""
		out.Conns = append(out.Conns, c)
	}
	plain, err := json.Marshal(out)
	if err != nil {
		return 0, err
	}
	data, err := sealBundle(plain, passphrase)
	if err != nil {
		return 0, err
	}
	if dir := filepath.Dir(path); dir != "." && dir != "" {
		if err := os.MkdirAll(dir, 0o700); err != nil {
			return 0, err
		}
	}
	if err := os.WriteFile(path, data, 0o600); err != nil {
		return 0, err
	}
	return len(out.Conns), nil
}

// sealBundle 组装并加密一个 DB-G 文件。
func sealBundle(plain []byte, passphrase string) ([]byte, error) {
	salt := make([]byte, bundleSaltLen)
	if _, err := rand.Read(salt); err != nil {
		return nil, err
	}
	key, err := pbkdf2.Key(sha256.New, passphrase, salt, bundleIter, bundleKeyLen)
	if err != nil {
		return nil, err
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, err
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return nil, err
	}
	nonce := make([]byte, gcm.NonceSize())
	if _, err := rand.Read(nonce); err != nil {
		return nil, err
	}
	header := append(append([]byte{}, bundleMagic[:]...), bundleVersion)
	var buf bytes.Buffer
	buf.Write(header)
	buf.Write(salt)
	buf.Write(nonce)
	buf.Write(gcm.Seal(nil, nonce, plain, header))
	return buf.Bytes(), nil
}

// parseBundle 校验文件头并解密出明文 JSON。
func parseBundle(data []byte, passphrase string) ([]byte, error) {
	headLen := len(bundleMagic) + 1
	if len(data) < headLen+bundleSaltLen+12 {
		return nil, errors.New(locales.BundleInvalid())
	}
	if !bytes.Equal(data[:len(bundleMagic)], bundleMagic[:]) {
		return nil, errors.New(locales.BundleInvalid())
	}
	version := data[len(bundleMagic)]
	if version != bundleVersion {
		return nil, errors.New(locales.BundleVersion(int(version)))
	}
	header := data[:headLen]
	salt := data[headLen : headLen+bundleSaltLen]
	body := data[headLen+bundleSaltLen:]
	key, err := pbkdf2.Key(sha256.New, passphrase, salt, bundleIter, bundleKeyLen)
	if err != nil {
		return nil, err
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, err
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return nil, err
	}
	if len(body) < gcm.NonceSize() {
		return nil, errors.New(locales.BundleInvalid())
	}
	nonce, sealed := body[:gcm.NonceSize()], body[gcm.NonceSize():]
	plain, err := gcm.Open(nil, nonce, sealed, header)
	if err != nil {
		return nil, errors.New(locales.BundleWrongPass())
	}
	return plain, nil
}

// profileKey 是导入去重的关键字段（不含密码与 id）。
func profileKey(p ConnProfile) string {
	return fmt.Sprintf("%s|%s|%d|%s|%s|%s|%s", p.Kind, p.Host, p.Port, p.User, p.Database, p.Path, p.Name)
}

// ImportProfiles 用口令解密 DB-G 文件，返回需要新增的连接与跳过的重复条数。
// 去重：与 existing（或文件内前一条）关键字段完全相同的跳过；导入的 id 若与
// existing 冲突则重新生成。
func ImportProfiles(path string, existing []ConnProfile, passphrase string) ([]ConnProfile, int, error) {
	if passphrase == "" {
		return nil, 0, errors.New(locales.BundlePassEmpty())
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, 0, err
	}
	plain, err := parseBundle(data, passphrase)
	if err != nil {
		return nil, 0, err
	}
	var bundle ProfileBundle
	if err := json.Unmarshal(plain, &bundle); err != nil {
		return nil, 0, errors.New(locales.BundleInvalid())
	}
	known := map[string]bool{}
	for _, p := range existing {
		known[profileKey(p)] = true
	}
	ids := map[string]bool{}
	for _, p := range existing {
		ids[p.ID] = true
	}
	var out []ConnProfile
	skipped := 0
	for _, p := range bundle.Conns {
		key := profileKey(p)
		if known[key] {
			skipped++
			continue
		}
		known[key] = true
		if p.ID == "" || ids[p.ID] {
			id, err := genID()
			if err != nil {
				return nil, 0, err
			}
			p.ID = id
		}
		ids[p.ID] = true
		out = append(out, p)
	}
	return out, skipped, nil
}
