package app

import (
	"path/filepath"
	"unicode/utf8"

	"db-g/locales"
)

// ExportPrefs 是结果导出的默认格式与选项，保存在 export.json。
type ExportPrefs struct {
	Format    string `json:"format"`    // csv / json / jsonl / insert
	Delimiter string `json:"delimiter"` // CSV 分隔符，单个字符
	Quote     string `json:"quote"`     // CSV 引用符，单个字符
	Header    bool   `json:"header"`    // CSV 是否先写列名
	RowLimit  int    `json:"rowLimit"`  // 最多导出的行数；0 = 不限
}

// ExportOptions 是导出逻辑真正使用的选项。
type ExportOptions struct {
	Delimiter rune
	Quote     rune
	Header    bool
	Limit     int // 0 = 不限
}

// 导出格式。
const (
	ExportFormatCSV    = "csv"
	ExportFormatJSON   = "json"
	ExportFormatJSONL  = "jsonl"
	ExportFormatInsert = "insert"
)

const (
	DefaultExportDelimiter = ","
	DefaultExportQuote     = `"`
	MaxExportRowLimit      = 1_000_000_000
)

// DefaultExportPrefs 返回默认导出设置：CSV、逗号、双引号、带列名、不限行数。
func DefaultExportPrefs() ExportPrefs {
	return ExportPrefs{
		Format:    ExportFormatCSV,
		Delimiter: DefaultExportDelimiter,
		Quote:     DefaultExportQuote,
		Header:    true,
	}
}

// NormalizeExportPrefs 把缺省/越界的导出设置回退到默认值或允许范围。
func NormalizeExportPrefs(p ExportPrefs) ExportPrefs {
	switch p.Format {
	case ExportFormatCSV, ExportFormatJSON, ExportFormatJSONL, ExportFormatInsert:
	default:
		p.Format = ExportFormatCSV
	}
	switch p.Quote {
	case `"`, `'`:
	default:
		p.Quote = DefaultExportQuote
	}
	p.Delimiter = normalizeExportChar(p.Delimiter, DefaultExportDelimiter, p.Quote)
	switch p.Delimiter {
	case ",", ";", "\t", "|":
	default:
		p.Delimiter = DefaultExportDelimiter
	}
	if p.RowLimit < 0 {
		p.RowLimit = 0
	}
	if p.RowLimit > MaxExportRowLimit {
		p.RowLimit = MaxExportRowLimit
	}
	return p
}

// normalizeExportChar 只接受单个字符；fallback 在缺省或非法时使用。
// forbidden 里的字符（引用符）不能作为分隔符，避免 CSV 无法解析。
func normalizeExportChar(s, fallback, forbidden string) string {
	if utf8.RuneCountInString(s) != 1 {
		return fallback
	}
	r, _ := utf8.DecodeRuneInString(s)
	if r == '\r' || r == '\n' || r == 0 {
		return fallback
	}
	for _, f := range forbidden {
		if r == f {
			return fallback
		}
	}
	return string(r)
}

// Options 把落盘设置转成导出选项。
func (p ExportPrefs) Options() ExportOptions {
	p = NormalizeExportPrefs(p)
	d, _ := utf8.DecodeRuneInString(p.Delimiter)
	q, _ := utf8.DecodeRuneInString(p.Quote)
	return NormalizeExportOptions(ExportOptions{
		Delimiter: d,
		Quote:     q,
		Header:    p.Header,
		Limit:     p.RowLimit,
	})
}

// DefaultExportOptions 返回默认导出选项：CSV、逗号、双引号、带列名、不限行数。
func DefaultExportOptions() ExportOptions {
	return ExportOptions{Delimiter: ',', Quote: '"', Header: true}
}

// NormalizeExportOptions 把缺省/越界的导出选项回退到默认值或允许范围。
func NormalizeExportOptions(o ExportOptions) ExportOptions {
	if o.Delimiter == 0 || o.Delimiter == '\r' || o.Delimiter == '\n' || o.Delimiter == o.Quote {
		o.Delimiter = ','
	}
	if o.Quote != '"' && o.Quote != '\'' {
		o.Quote = '"'
	}
	if o.Limit < 0 {
		o.Limit = 0
	}
	if o.Limit > MaxExportRowLimit {
		o.Limit = MaxExportRowLimit
	}
	return o
}

// DefaultExportPrefsPath 返回导出设置路径（与连接库同目录）。
func DefaultExportPrefsPath() string {
	return filepath.Join(AppConfigDir(), "export.json")
}

// LoadExportPrefs 读导出设置；文件不存在或损坏时用默认值。
func LoadExportPrefs(path string) (ExportPrefs, string) {
	prefs := DefaultExportPrefs()
	found, err := loadJSONFile(path, &prefs)
	if err != nil {
		if !found {
			return DefaultExportPrefs(), locales.AppExportPrefsReadFailed(err.Error())
		}
		return DefaultExportPrefs(), locales.AppExportPrefsCorrupt(err.Error())
	}
	if !found {
		return DefaultExportPrefs(), ""
	}
	return NormalizeExportPrefs(prefs), ""
}

// SaveExportPrefs 写回导出设置（0600，先写临时文件再改名）。
func SaveExportPrefs(path string, prefs ExportPrefs) error {
	return saveJSONFile(path, NormalizeExportPrefs(prefs), 0o755)
}
