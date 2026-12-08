package ui

import (
	"strings"

	"github.com/egoist/mygo/ui"

	"db-g/app"
	"db-g/engine"
)

// treeModel 是左侧数据源/对象树的数据与加载状态。它不构建控件、不读 mygo；
// 视图只通过下面的只读访问器取数据，加载由 ensure* 在展开/连接事件里推进。
type treeModel struct {
	Expand           map[string]bool
	Open             map[string]*bool
	Data             map[string]map[engine.ObjectKind][]engine.DBObject
	TableDetails     map[string]*tableDetail // 表/视图展开后的字段/索引/外键/触发器
	IndexMeta        map[string]engine.Index // schema|表|索引名 → 索引元数据（同级索引组用）
	IndexLoading     map[string]bool
	Counts           map[string]map[engine.ObjectKind]int
	Loading          map[string]bool
	PageStarted      map[string]bool
	Schemas          map[string][]string
	Keyspace         map[string]*keyspaceState // connID|db → Redis 键空间树
	SchemaLoading    map[string]bool           // connID → schema 列表加载中
	ConnSchema       map[string]string         // connID → 当前 schema/库（空 = 未选）
	Err              map[string]string
	Selected         string
	ObjSearch        *ui.Signal[string] // 搜索词；非空时过滤连接/文件夹/已加载对象
	FolderCollapsed  map[string]bool    // folderID → 收起；缺省 = 展开
	MetaCache        *app.MetaCache
	MetaCacheTried   map[string]bool
	MetaCacheLoading map[string]bool
	MetaCacheStale   map[string]bool
	MetaSaveSeq      map[string]uint64
	GroupStale       map[string]bool // 过期缓存的分组；展开时替换首页
	Gen              uint64          // 重载/删除时递增，丢弃旧的异步结果

	// 批量选择模式（仅内存）：Selecting 期间行点击只切换勾选，不连接/拖拽。
	Selecting       bool
	SelectedConns   map[string]bool
	BatchDeleteOpen bool
	BatchDeleteIDs  []string
}

// schemaNodeKey 是对象树里一个 schema/库节点的稳定键。
func schemaNodeKey(connID, schema string) string { return connID + "|" + schema + "|schema" }

// groupOpenPtr 返回分组的展开状态指针；没有时按 def 建一个。
func (m *treeModel) groupOpenPtr(key string, def bool) *bool {
	if m.Open == nil {
		m.Open = map[string]*bool{}
	}
	if p, ok := m.Open[key]; ok {
		return p
	}
	p := new(bool)
	*p = def
	m.Open[key] = p
	return p
}

// isOpen 报告分组是否展开；缺省值由 def 给出，不创建状态。
func (m *treeModel) isOpen(key string, def bool) bool {
	if p, ok := m.Open[key]; ok && p != nil {
		return *p
	}
	return def
}

// setOpen 设置分组展开状态，缺省时创建。
func (m *treeModel) setOpen(key string, open bool) { *m.groupOpenPtr(key, open) = open }

// anyDetailOpen 报告某对象分组里是否有展开的表详情。展开详情时行高不再统一，
// 窗口化需要把这些子行一起算进去。
func (m *treeModel) anyDetailOpen(base string) bool {
	prefix := base + "|table|"
	for key, open := range m.Open {
		if open != nil && *open && strings.HasPrefix(key, prefix) {
			return true
		}
	}
	return false
}

// objects 返回某 schema 下某类型的已加载对象。
func (m *treeModel) objects(base string, kind engine.ObjectKind) []engine.DBObject {
	if byKind := m.Data[base]; byKind != nil {
		return byKind[kind]
	}
	return nil
}

// countOf 返回某组的总数；ok=false 表示未知（仍在加载或驱动不支持计数）。
func (m *treeModel) countOf(base string, kind engine.ObjectKind) (int, bool) {
	mCounts, ok := m.Counts[base]
	if !ok {
		return 0, false
	}
	return mCounts[kind], true
}

// detailOf 返回已缓存的表详情；没有返回 nil。
func (m *treeModel) detailOf(key string) *tableDetail { return m.TableDetails[key] }

// indexMetaOf 返回已缓存的索引元数据。
func (m *treeModel) indexMetaOf(key string) (engine.Index, bool) {
	ix, ok := m.IndexMeta[key]
	return ix, ok
}
