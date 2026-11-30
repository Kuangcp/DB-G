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
	bundleVersion    byte = 2
	bundleMinVersion byte = 1
	bundleSaltLen         = 16
	bundleIter            = 600_000
	bundleKeyLen          = 32
)

// BundleFileName 返回按导出时刻命名的 DB-G 文件名，例如 20261129_001346.dbg。
func BundleFileName(t time.Time) string {
	return t.Format("20060102_150405") + ".dbg"
}

// ProfileBundle 是连接档案导出文件里的明文内容；Folders 保留完整侧栏树。
type ProfileBundle struct {
	Version    int           `json:"version"`
	ExportedAt int64         `json:"exportedAt"`
	Folders    []ConnFolder  `json:"folders,omitempty"`
	Conns      []ConnProfile `json:"conns"`
}

// ProfileImport 是一次导入的落地计划：文件夹父级在前，连接仍带导出时的 FolderID，
// 由 UI 在创建文件夹时建立旧 ID → 新 ID 的映射。
type ProfileImport struct {
	Folders []ConnFolder
	Conns   []ConnProfile
	Skipped int
}

// ExportProfiles 用口令加密全部连接档案与文件夹树（含密码）写成二进制 .dbg 文件；文件 0600。
func ExportProfiles(path string, conns []ConnProfile, folders []ConnFolder, passphrase string) (int, error) {
	if passphrase == "" {
		return 0, errors.New(locales.BundlePassEmpty())
	}
	folderIDs := make(map[string]bool, len(folders))
	for _, f := range folders {
		folderIDs[f.ID] = true
	}
	out := ProfileBundle{Version: int(bundleVersion), ExportedAt: time.Now().UnixMilli(), Folders: folders}
	for _, c := range conns {
		if c.FolderID != "" && !folderIDs[c.FolderID] {
			c.FolderID = ""
		}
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
	if version < bundleMinVersion || version > bundleVersion {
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

// ImportProfiles 用口令解密 DB-G 文件，返回文件夹树与需要新增的连接。
// 去重：与 existing（或文件内前一条）关键字段完全相同的连接跳过；导入的 id 若与
// existing 冲突则重新生成。文件夹按父级在前排序，连接保留导出时的 FolderID。
func ImportProfiles(path string, existing []ConnProfile, passphrase string) (ProfileImport, error) {
	if passphrase == "" {
		return ProfileImport{}, errors.New(locales.BundlePassEmpty())
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return ProfileImport{}, err
	}
	plain, err := parseBundle(data, passphrase)
	if err != nil {
		return ProfileImport{}, err
	}
	var bundle ProfileBundle
	if err := json.Unmarshal(plain, &bundle); err != nil {
		return ProfileImport{}, errors.New(locales.BundleInvalid())
	}
	folders := orderedFolders(bundle.Folders)
	folderIDs := make(map[string]bool, len(folders))
	for _, f := range folders {
		folderIDs[f.ID] = true
	}
	known := map[string]bool{}
	for _, p := range existing {
		known[profileKey(p)] = true
	}
	ids := map[string]bool{}
	for _, p := range existing {
		ids[p.ID] = true
	}
	out := ProfileImport{Folders: folders}
	for _, p := range bundle.Conns {
		key := profileKey(p)
		if known[key] {
			out.Skipped++
			continue
		}
		known[key] = true
		if p.ID == "" || ids[p.ID] {
			id, err := genID()
			if err != nil {
				return ProfileImport{}, err
			}
			p.ID = id
		}
		ids[p.ID] = true
		if p.FolderID != "" && !folderIDs[p.FolderID] {
			p.FolderID = ""
		}
		out.Conns = append(out.Conns, p)
	}
	return out, nil
}

// orderedFolders 按父级在前返回文件夹，保留同层原有顺序；未知父级或环回落到根级。
func orderedFolders(folders []ConnFolder) []ConnFolder {
	byParent := make(map[string][]ConnFolder, len(folders))
	ids := make(map[string]bool, len(folders))
	for _, f := range folders {
		ids[f.ID] = true
	}
	for _, f := range folders {
		if f.ParentID != "" && !ids[f.ParentID] {
			f.ParentID = ""
		}
		byParent[f.ParentID] = append(byParent[f.ParentID], f)
	}
	out := make([]ConnFolder, 0, len(folders))
	seen := make(map[string]bool, len(folders))
	var walk func(string)
	walk = func(parent string) {
		for _, f := range byParent[parent] {
			if seen[f.ID] {
				continue
			}
			seen[f.ID] = true
			out = append(out, f)
			walk(f.ID)
		}
	}
	walk("")
	for _, f := range folders {
		if seen[f.ID] {
			continue
		}
		f.ParentID = ""
		out = append(out, f)
		seen[f.ID] = true
	}
	return out
}
