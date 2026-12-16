package app

import (
	"encoding/json"
	"errors"
	"strings"
)

// 连接配置分享：把一个数据源的完整连接字段（含明文密码）序列化成带版本号的 JSON，
// 放进剪贴板传给另一台机器的 db-g。只含连接本身，不带本机 ID、文件夹与使用时间。

// ConnShareFormat 是分享文档的格式标识。
const ConnShareFormat = "db-g.connection"

// ConnShareVersion 是分享文档的当前版本。
const ConnShareVersion = 1

// ErrConnShareInvalid 表示剪贴板内容不是可识别的 db-g 连接分享文档。
var ErrConnShareInvalid = errors.New("invalid db-g connection share")

// connShareProfile 是分享文档里的连接字段；刻意不含 ID/FolderID/LastUsedAt。
type connShareProfile struct {
	Name            string            `json:"name"`
	Kind            string            `json:"kind"`
	Path            string            `json:"path,omitempty"`
	Host            string            `json:"host,omitempty"`
	Port            int               `json:"port,omitempty"`
	User            string            `json:"user,omitempty"`
	Password        string            `json:"password,omitempty"`
	Database        string            `json:"database,omitempty"`
	Protocol        string            `json:"protocol,omitempty"`
	KeySep          string            `json:"keySep,omitempty"`
	Params          string            `json:"params,omitempty"`
	Options         map[string]string `json:"options,omitempty"`
	Secrets         map[string]string `json:"secrets,omitempty"`
	TLS             bool              `json:"tls,omitempty"`
	TLSCA           string            `json:"tlsCA,omitempty"`
	TLSInsecure     bool              `json:"tlsInsecure,omitempty"`
	QueryTimeout    int               `json:"queryTimeout,omitempty"`
	GuardBlock      bool              `json:"guardBlock,omitempty"`
	AIContextStrict bool              `json:"aiContextStrict,omitempty"`
	AIMaskColumns   []string          `json:"aiMaskColumns,omitempty"`
	Tags            []ConnTag         `json:"tags,omitempty"`
}

type connShareDoc struct {
	Format     string           `json:"db-g"`
	Version    int              `json:"version"`
	Connection connShareProfile `json:"connection"`
}

// ExportConnProfile 把连接配置编码成可分享的 JSON 文本（含明文密码）。
func ExportConnProfile(p ConnProfile) string {
	doc := connShareDoc{
		Format:  ConnShareFormat,
		Version: ConnShareVersion,
		Connection: connShareProfile{
			Name:            p.Name,
			Kind:            p.Kind,
			Path:            p.Path,
			Host:            p.Host,
			Port:            p.Port,
			User:            p.User,
			Password:        p.Password,
			Database:        p.Database,
			Protocol:        p.Protocol,
			KeySep:          p.KeySep,
			Params:          p.Params,
			Options:         cloneStringMap(p.Options),
			Secrets:         cloneStringMap(p.Secrets),
			TLS:             p.TLS,
			TLSCA:           p.TLSCA,
			TLSInsecure:     p.TLSInsecure,
			QueryTimeout:    p.QueryTimeout,
			GuardBlock:      p.GuardBlock,
			AIContextStrict: p.AIContextStrict,
			AIMaskColumns:   NormalizeAIMaskColumns(p.AIMaskColumns),
			Tags:            NormalizeTags(p.Tags),
		},
	}
	b, err := json.MarshalIndent(doc, "", "  ")
	if err != nil {
		// 字段全是字符串/布尔/整数，编码不会失败。
		return ""
	}
	return string(b)
}

// ParseConnProfileExport 解析分享文档；格式不符返回 ErrConnShareInvalid。
func ParseConnProfileExport(raw string) (ConnProfile, error) {
	var doc connShareDoc
	if err := json.Unmarshal([]byte(strings.TrimSpace(raw)), &doc); err != nil {
		return ConnProfile{}, ErrConnShareInvalid
	}
	if doc.Format != ConnShareFormat || doc.Version != ConnShareVersion {
		return ConnProfile{}, ErrConnShareInvalid
	}
	s := doc.Connection
	if strings.TrimSpace(s.Kind) == "" {
		return ConnProfile{}, ErrConnShareInvalid
	}
	return ConnProfile{
		Name:            s.Name,
		Kind:            s.Kind,
		Path:            s.Path,
		Host:            s.Host,
		Port:            s.Port,
		User:            s.User,
		Password:        s.Password,
		Database:        s.Database,
		Protocol:        s.Protocol,
		KeySep:          s.KeySep,
		Params:          s.Params,
		Options:         cloneStringMap(s.Options),
		Secrets:         cloneStringMap(s.Secrets),
		TLS:             s.TLS,
		TLSCA:           s.TLSCA,
		TLSInsecure:     s.TLSInsecure,
		QueryTimeout:    s.QueryTimeout,
		GuardBlock:      s.GuardBlock,
		AIContextStrict: s.AIContextStrict,
		AIMaskColumns:   NormalizeAIMaskColumns(s.AIMaskColumns),
		Tags:            NormalizeTags(s.Tags),
	}, nil
}
