package engine

import (
	"context"
	"errors"
	"time"
)

// ErrKeyChanged 表示保存前发现键已被其他客户端修改（指纹不一致）。
var ErrKeyChanged = errors.New("engine: key changed")

// KeyInfo 是键空间扫描出的一个键。
type KeyInfo struct {
	Key      string
	Type     string        // string/hash/list/set/zset/stream/none
	TTL      time.Duration // <0：-1 永久、-2 已不存在
	Size     int64         // MEMORY USAGE；-1 未知
	Encoding string        // OBJECT ENCODING；空 = 未知
}

// KeyScan 是一页键空间扫描结果；Cursor 是不透明续扫令牌（Cluster 下含节点信息）。
type KeyScan struct {
	Keys      []KeyInfo
	Cursor    string
	Done      bool
	Restarted bool // Cluster 拓扑变化导致令牌失效，已从首页重扫
}

// KeyValue 是单个键的类型化读取结果。Columns/Rows 直接交给结果网格。
type KeyValue struct {
	Type      string
	Columns   []string
	Rows      [][]any
	Total     int64  // HLEN/LLEN/SCARD/ZCARD/XLEN/STRLEN；-1 未知
	Cursor    string // HSCAN/SSCAN 下一页
	After     string // 下一页起点（stream 为最后一条 ID）
	Before    string // 上一页终点（stream 为当前页第一条 ID，XREVRANGE 用）
	HasBefore bool   // stream 当前页之前还有条目
	Done      bool
	TTL       time.Duration
	Size      int64
	Encoding  string
	Truncated bool
	// Unsupported 表示服务端返回了未接入的类型（如模块类型）；Type 保留原始类型名，
	// 内容为空，UI 只展示“暂不支持”的说明。
	Unsupported bool
	// stream 元信息（XINFO STREAM），仅 Type=="stream" 时填充。
	StreamLastID       string
	StreamMaxDeletedID string
	StreamGroups       int64
	// Fingerprint 是 DUMP 结果的哈希，用于保存前的乐观并发检查。
	Fingerprint string
}

// KeyEntry 是一次类型化编辑里的一个字段/成员/元素。
type KeyEntry struct {
	Field   string  // hash field / set member / zset member
	Value   string  // hash value / list value
	Score   float64 // zset score
	Index   int64   // list index
	Orig    string  // 字段/成员改名前的名字；空 = 新增
	Deleted bool    // KeySetEntries 中表示删除该字段/成员
}

// ListSet 是 KeyListApply 里按原始索引替换值的一项。
type ListSet struct {
	Index int64
	Value string
}

// ListInsertion 是 KeyListApply 里的一次插入；Index 是原始索引（删除发生前）。
type ListInsertion struct {
	Index int64
	Value string
	After bool // true = 插到该元素之后
}

// KeyEditOp 是键编辑操作。
type KeyEditOp int

const (
	KeyReplaceValue  KeyEditOp = iota // string：SET ... KEEPTTL
	KeySetEntries                     // hash/set/zset：设置或改名
	KeyDeleteEntries                  // hash/set/zset：删除字段/成员
	KeyExpire                         // TTL<=0 表示 PERSIST
	KeyListSet                        // list：按 Index 改值
	KeyListPush                       // list：Left 决定方向
	KeyListDelete                     // list：删除 Index 指定的单个元素
	KeyListInsert                     // list：在 Index 指定元素前/后插入 Value
	KeyListApply                      // list：一次提交 Sets/Deletes/Inserts（索引均为原始索引）
	KeyStreamAdd                      // stream：按 ID（空 = *）追加一条，Entries 是字段/值
	KeyStreamDelete                   // stream：删除 IDs 指定的条目
)

// KeyEdit 是一次保存的全部变更；Force 跳过指纹冲突检查。
type KeyEdit struct {
	Op      KeyEditOp
	Value   string // string 新值
	Entries []KeyEntry
	TTL     time.Duration
	Left    bool     // KeyListPush：true = LPUSH
	After   bool     // KeyListInsert：true = 插到 Index 之后
	ID      string   // KeyStreamAdd：新条目 ID（空或 "*" = 自动生成）
	IDs     []string // KeyStreamDelete：要删除的条目 ID
	// KeyListApply：索引都相对本次读取的原始列表；Deletes 与 Inserts 可以同时出现。
	Sets    []ListSet
	Deletes []int64
	Inserts []ListInsertion
	Expect  string // 读取时的 Fingerprint
	Force   bool
}

// KeyMutator 是键值数据源的可选写入能力。
type KeyMutator interface {
	EditKey(ctx context.Context, database, key string, edit KeyEdit) error
	DeleteKey(ctx context.Context, database, key, expect string, force bool) error
	RenameKey(ctx context.Context, database, key, newKey, expect string, force bool) error
}

// KeyScanner 是键值数据源的可选能力接口：键空间分页 + 单键类型化读取。
type KeyScanner interface {
	ScanKeys(ctx context.Context, database, cursor, match string, count int) (KeyScan, error)
	KeyCount(ctx context.Context, database string) (int64, error)
	ReadKey(ctx context.Context, database, key, cursor, after, before string, offset, limit int) (*KeyValue, error)
}

// StreamGroup 是 XINFO GROUPS 的一行。
type StreamGroup struct {
	Name            string
	Consumers       int64
	Pending         int64
	LastDeliveredID string
	Lag             int64 // -1 表示服务端未提供
}

// StreamPendingConsumer 是 XPENDING 摘要里的一个消费者。
type StreamPendingConsumer struct {
	Name    string
	Pending int64
}

// StreamPending 是 XPENDING 的摘要（不展开完整 PEL）。
type StreamPending struct {
	Count     int64
	MinID     string
	MaxID     string
	Consumers []StreamPendingConsumer
}

// StreamInspector 是流键消费组/pending 的可选读取能力。
type StreamInspector interface {
	StreamGroups(ctx context.Context, database, key string) ([]StreamGroup, error)
	StreamPending(ctx context.Context, database, key, group string) (StreamPending, error)
}

// ErrKeyExists 表示新建键时目标名称已被占用。
var ErrKeyExists = errors.New("engine: key already exists")

// KeyCreate 描述新建键的初始内容：集合类至少带一个初始元素。
type KeyCreate struct {
	Type  string  // string/hash/list/set/zset/stream
	Field string  // hash field / stream field / zset member
	Value string  // string/hash/list/set/stream 的值
	Score float64 // zset 分数
}

// KeyCreator 是键值数据源的可选新建键能力。
type KeyCreator interface {
	CreateKey(ctx context.Context, database, key string, create KeyCreate) error
}
