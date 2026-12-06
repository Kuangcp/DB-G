package app

import (
	"path/filepath"
	"regexp"
	"strings"

	"db-g/locales"
)

// Snippet 是一条用户配置的 SQL 片段：在编辑器里输入 Key 的前缀即可补全，
// 选中后整词替换为 Body。
type Snippet struct {
	Key  string `json:"key"`
	Body string `json:"body"`
}

// SnippetPrefs 是片段配置（snippets.json）。
type SnippetPrefs struct {
	Items []Snippet `json:"items"`
}

const (
	// MaxSnippetKeyLength 是触发词的最大长度。
	MaxSnippetKeyLength = 64
	// MaxSnippetBodyBytes 是单条片段内容的上限。
	MaxSnippetBodyBytes = 16 << 10
	// MaxSnippetCount 是片段总数上限。
	MaxSnippetCount = 500
)

// snippetKeyPattern 限定触发词为 SQL 标识符形态：字母/下划线开头，
// 后接字母、数字、下划线。编辑器按单词字符做前缀过滤与整词替换，
// 超出这个字符集的 key 会补不出来或替换范围不对。
var snippetKeyPattern = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*$`)

// 片段校验错误；显示时按当前语言解析。
var (
	ErrSnippetKeyEmpty     = newLocaleError(locales.AppErrSnippetKeyEmpty)
	ErrSnippetKeyInvalid   = newLocaleError(locales.AppErrSnippetKeyInvalid)
	ErrSnippetKeyDuplicate = newLocaleError(locales.AppErrSnippetKeyDuplicate)
	ErrSnippetBodyEmpty    = newLocaleError(locales.AppErrSnippetBodyEmpty)
	ErrSnippetBodyTooLarge = newLocaleError(func() string {
		return locales.AppErrSnippetBodyTooLarge(MaxSnippetBodyBytes / 1024)
	})
	ErrSnippetsFull = newLocaleError(func() string {
		return locales.AppErrSnippetsFull(MaxSnippetCount)
	})
)

// NormalizeSnippet 校验一条片段并去掉 key 的首尾空白；Body 原样保留
// （尾随空格常常是有意的，例如 "select count(*) from "）。
func NormalizeSnippet(key, body string) (Snippet, error) {
	key = strings.TrimSpace(key)
	if key == "" {
		return Snippet{}, ErrSnippetKeyEmpty
	}
	if len(key) > MaxSnippetKeyLength || !snippetKeyPattern.MatchString(key) {
		return Snippet{}, ErrSnippetKeyInvalid
	}
	if strings.TrimSpace(body) == "" {
		return Snippet{}, ErrSnippetBodyEmpty
	}
	if len(body) > MaxSnippetBodyBytes {
		return Snippet{}, ErrSnippetBodyTooLarge
	}
	return Snippet{Key: key, Body: body}, nil
}

// ValidateSnippet 校验一条待保存的片段：NormalizeSnippet 加上大小写不敏感的
// 查重与总数上限。skip 是编辑已有条目时的下标（-1 表示新增）。
func ValidateSnippet(items []Snippet, key, body string, skip int) (Snippet, error) {
	sn, err := NormalizeSnippet(key, body)
	if err != nil {
		return Snippet{}, err
	}
	for i, it := range items {
		if i == skip {
			continue
		}
		if strings.EqualFold(it.Key, sn.Key) {
			return Snippet{}, ErrSnippetKeyDuplicate
		}
	}
	if skip < 0 && len(items) >= MaxSnippetCount {
		return Snippet{}, ErrSnippetsFull
	}
	return sn, nil
}

// NormalizeSnippets 丢弃非法/重复的条目并截断到上限，读盘与保存共用。
// 重复按大小写不敏感比较，先出现的保留。
func NormalizeSnippets(items []Snippet) []Snippet {
	out := make([]Snippet, 0, min(len(items), MaxSnippetCount))
	seen := make(map[string]bool, len(out))
	for _, it := range items {
		sn, err := NormalizeSnippet(it.Key, it.Body)
		if err != nil {
			continue
		}
		low := strings.ToLower(sn.Key)
		if seen[low] {
			continue
		}
		seen[low] = true
		out = append(out, sn)
		if len(out) == MaxSnippetCount {
			break
		}
	}
	return out
}

// DefaultSnippetPrefsPath 返回片段设置路径（与连接库同目录）。
func DefaultSnippetPrefsPath() string {
	return filepath.Join(AppConfigDir(), "snippets.json")
}

// LoadSnippets 读片段设置；文件不存在或损坏时返回空列表。
func LoadSnippets(path string) (SnippetPrefs, string) {
	var prefs SnippetPrefs
	found, err := loadJSONFile(path, &prefs)
	if err != nil {
		if !found {
			return SnippetPrefs{}, locales.AppSnippetPrefsReadFailed(err.Error())
		}
		return SnippetPrefs{}, locales.AppSnippetPrefsCorrupt(err.Error())
	}
	if !found {
		return SnippetPrefs{}, ""
	}
	return SnippetPrefs{Items: NormalizeSnippets(prefs.Items)}, ""
}

// SaveSnippets 归一化后写回片段设置（0600，先写临时文件再改名）。
func SaveSnippets(path string, prefs SnippetPrefs) error {
	return saveJSONFile(path, SnippetPrefs{Items: NormalizeSnippets(prefs.Items)}, 0o755)
}
