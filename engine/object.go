package engine

import (
	"context"
	"strconv"
)

// ObjectKind 是对象树中的条目类型。
//
// 新值只能追加在末尾：元数据缓存 meta/<connID>.json 用整数作为 JSON key，
// 重排会让旧缓存把对象读成另一种类型。
type ObjectKind int

const (
	ObjectTable ObjectKind = iota
	ObjectView
	ObjectIndex
	ObjectTrigger
	ObjectFunction
	ObjectProcedure
	ObjectSequence
	ObjectEvent
	ObjectMaterializedView
	ObjectDictionary
)

// String 返回稳定的类型键，供树分组键、标签页 id 与缓存使用。
func (k ObjectKind) String() string {
	switch k {
	case ObjectTable:
		return "table"
	case ObjectView:
		return "view"
	case ObjectIndex:
		return "index"
	case ObjectTrigger:
		return "trigger"
	case ObjectFunction:
		return "function"
	case ObjectProcedure:
		return "procedure"
	case ObjectSequence:
		return "sequence"
	case ObjectEvent:
		return "event"
	case ObjectMaterializedView:
		return "materialized-view"
	case ObjectDictionary:
		return "dictionary"
	default:
		return "object-" + strconv.Itoa(int(k))
	}
}

// ObjectKindFromString 是 ObjectKind.String 的反向解析；未知键返回 false。
func ObjectKindFromString(s string) (ObjectKind, bool) {
	switch s {
	case "table":
		return ObjectTable, true
	case "view":
		return ObjectView, true
	case "index":
		return ObjectIndex, true
	case "trigger":
		return ObjectTrigger, true
	case "function":
		return ObjectFunction, true
	case "procedure":
		return ObjectProcedure, true
	case "sequence":
		return ObjectSequence, true
	case "event":
		return ObjectEvent, true
	case "materialized-view":
		return ObjectMaterializedView, true
	case "dictionary":
		return ObjectDictionary, true
	}
	return 0, false
}

// DBObject 是对象树枚举出的一个条目。
type DBObject struct {
	Kind      ObjectKind
	Name      string
	Schema    string // 多 schema 数据源的非默认 schema；空 = 默认/无 schema
	Owner     string // 所属表（触发器、索引）；没有所属关系时为空
	Signature string // 例程参数签名（PostgreSQL 重载函数/过程）；没有重载概念时为空
	Comment   string // 对象注释/描述；数据源不支持或没有注释时为空
}

// ObjectType 声明某种数据源支持的一种对象类型及其能力。
type ObjectType struct {
	Kind ObjectKind
	DDL  bool // 该类型对象能否取 DDL
}

// SchemaObjectLister 是可选能力接口：按 schema/库枚举对象。
type SchemaObjectLister interface {
	ObjectsIn(ctx context.Context, schema string, kind ObjectKind) ([]DBObject, error)
}

// SchemaLister 是可选能力接口：数据源有多个 schema/库可切换（PG、MySQL、CK、Redis DB）。
// 只要求列名；是否支持对象由 SchemaObjectLister 单独判断（Redis 有 DB 但没有对象树）。
type SchemaLister interface {
	Schemas(ctx context.Context) ([]string, error)
}

// ObjectCounter 是可选能力接口：快速返回某 schema 下各类型对象的数量。
// 大库（几万张表）先只取计数，树分组标题即可显示总数，不拉对象正文。
type ObjectCounter interface {
	ObjectCounts(ctx context.Context, schema string) (map[ObjectKind]int, error)
}

// PagedObjectLister 是可选能力接口：按 offset/limit 分页枚举某类型对象。
// schema 为空表示默认 schema；limit <= 0 表示不限制。
type PagedObjectLister interface {
	ObjectsPage(ctx context.Context, schema string, kind ObjectKind, offset, limit int) ([]DBObject, error)
}
