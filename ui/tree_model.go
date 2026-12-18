package ui

import (
	"github.com/egoist/mygo/ui"

	"db-g/app"
	"db-g/engine"
)

// treeState 是树的数据缓存。它放在 Store 里，所有写入走 treeModel.update，
// 读侧只拿快照；展开/选中/加载等 UI 状态分别由 Signal/Set 持有。
type treeState struct {
	Data   map[string]map[engine.ObjectKind][]engine.DBObject
	Counts map[string]map[engine.ObjectKind]int
}

// treeSearchIndex 是当前搜索词在某个数据版本上的匹配结果：对象按
// base/kind 过滤一次，连接是否有命中一并记下，避免同一帧里连接判定、
// 分组计数和叶子过滤各扫一遍。
type treeSearchIndex struct {
	Query   string
	Rev     uint64
	Objects map[string]map[engine.ObjectKind][]engine.DBObject
	Conns   map[string]bool
}

// treeModel 是左侧数据源/对象树的数据与加载状态。数据缓存是 Store，
// 展开状态是 Set；视图只通过访问器读快照，加载由事件/后台回调推进。
type treeModel struct {
	state *ui.Store[treeState]
	Rev   *ui.Signal[uint64] // 行模型版本；更新 State 时同步递增

	// Expanded 保存默认收起、当前展开的分组键；Closed 保存默认展开、
	// 被用户收起的分组键（例如每个连接下的「控制台」分组）。
	Expanded     *ui.Set[string]
	Closed       *ui.Set[string]
	ConnExpanded *ui.Set[string]

	TableDetails         map[string]*tableDetail // 表/视图展开后的字段/索引/外键/触发器
	IndexMeta            map[string]engine.Index // schema|表|索引名 → 索引元数据（同级索引组用）
	IndexLoading         map[string]bool
	Loading              map[string]bool
	PageStarted          map[string]bool
	GroupDone            map[string]bool // groupKey → 服务端已无更多对象（短页/到计数/到自动上限）
	MetaRetries          map[string]int  // 元数据请求键 → 已自动重试次数
	TableDetailStale     map[string]bool // 表详情缓存过期；展开时先用旧内容再后台刷新
	Schemas              map[string][]string
	Keyspace             map[string]*keyspaceState      // connID|db → Redis 键空间树
	KeyspaceStats        map[string]engine.KeyspaceStat // connID|db → Redis 键空间统计
	KeyspaceStatsLoading map[string]bool                // connID → 键空间统计加载中
	KeyspaceStatsTried   map[string]bool                // connID → 已尝试拉取键空间统计
	SchemaLoading        map[string]bool                // connID → schema 列表加载中
	ConnSchema           map[string]string              // connID → 当前 schema/库（空 = 未选）
	Err                  map[string]string
	Selected             string
	ObjSearch            *ui.Signal[string] // 搜索词；非空时过滤连接/文件夹/已加载对象
	searchRaw            string             // ObjSearch 的原始值，用于判断归一化缓存是否过期
	searchNeedle         string             // TrimSpace + ToLower 后的搜索词
	search               treeSearchIndex    // 当前搜索词与数据版本的匹配缓存
	FolderCollapsed      map[string]bool    // folderID → 收起；缺省 = 展开
	MetaCache            *app.MetaCache
	MetaCacheTried       map[string]bool
	MetaCacheLoading     map[string]bool
	MetaCacheStale       map[string]bool
	MetaSaveSeq          map[string]uint64
	GroupStale           map[string]bool // 过期缓存的分组；展开时替换首页
	Gen                  uint64          // 重载/删除时递增，丢弃旧的异步结果

	// 批量选择模式（仅内存）：Selecting 期间行点击只切换勾选，不连接/拖拽。
	Selecting       bool
	SelectedConns   map[string]bool
	BatchDeleteOpen bool
	BatchDeleteIDs  []string

	SchemaVersion *ui.Signal[int] // 顶栏 schema 选择变化版本
}

func newTreeModel() treeModel {
	return treeModel{
		state:                ui.NewStore(treeState{Data: map[string]map[engine.ObjectKind][]engine.DBObject{}, Counts: map[string]map[engine.ObjectKind]int{}}),
		Rev:                  ui.NewSignal(uint64(0)),
		Expanded:             ui.NewSet[string](),
		Closed:               ui.NewSet[string](),
		ConnExpanded:         ui.NewSet[string](),
		TableDetails:         map[string]*tableDetail{},
		IndexMeta:            map[string]engine.Index{},
		IndexLoading:         map[string]bool{},
		Loading:              map[string]bool{},
		PageStarted:          map[string]bool{},
		GroupDone:            map[string]bool{},
		MetaRetries:          map[string]int{},
		Schemas:              map[string][]string{},
		Keyspace:             map[string]*keyspaceState{},
		KeyspaceStats:        map[string]engine.KeyspaceStat{},
		KeyspaceStatsLoading: map[string]bool{},
		KeyspaceStatsTried:   map[string]bool{},
		SchemaLoading:        map[string]bool{},
		ConnSchema:           map[string]string{},
		Err:                  map[string]string{},
		FolderCollapsed:      map[string]bool{},
		MetaCacheTried:       map[string]bool{},
		MetaCacheLoading:     map[string]bool{},
		MetaCacheStale:       map[string]bool{},
		MetaSaveSeq:          map[string]uint64{},
		GroupStale:           map[string]bool{},
		TableDetailStale:     map[string]bool{},
		SelectedConns:        map[string]bool{},
		ObjSearch:            ui.NewSignal(""),
		SchemaVersion:        ui.NewSignal(0),
	}
}

// data 返回对象缓存快照。
func (m *treeModel) data() map[string]map[engine.ObjectKind][]engine.DBObject {
	return m.state.Peek().Data
}

// counts 返回计数缓存快照。
func (m *treeModel) counts() map[string]map[engine.ObjectKind]int {
	return m.state.Peek().Counts
}

// update 在 Store 里改缓存并递增行模型版本。
func (m *treeModel) update(fn func(s *treeState)) {
	m.state.Update(func(s *treeState) {
		if s.Data == nil {
			s.Data = map[string]map[engine.ObjectKind][]engine.DBObject{}
		}
		if s.Counts == nil {
			s.Counts = map[string]map[engine.ObjectKind]int{}
		}
		fn(s)
	})
	if m.Rev != nil {
		m.Rev.Set(m.Rev.Peek() + 1)
	}
}

// rev 是行模型版本，供视图建立 NewMemoFunc 键。
func (m *treeModel) rev() uint64 {
	if m.Rev == nil {
		return 0
	}
	return m.Rev.Get()
}

// connExpanded 报告数据源是否展开。
func (m *treeModel) connExpanded(id string) bool {
	if m.ConnExpanded == nil {
		return false
	}
	return m.ConnExpanded.PeekHas(id)
}

// setConnExpanded 设置数据源展开状态。
func (m *treeModel) setConnExpanded(id string, on bool) {
	if m.ConnExpanded == nil {
		m.ConnExpanded = ui.NewSet[string]()
	}
	m.ConnExpanded.Set(id, on)
}

// isOpen 报告分组是否展开；缺省值由 def 给出，不创建状态。
func (m *treeModel) isOpen(key string, def bool) bool {
	if def {
		if m.Closed == nil {
			return true
		}
		return !m.Closed.PeekHas(key)
	}
	if m.Expanded == nil {
		return false
	}
	return m.Expanded.PeekHas(key)
}

// toggleGroup 翻转分组的展开状态。
func (m *treeModel) toggleGroup(key string, def bool) bool {
	open := !m.isOpen(key, def)
	if def {
		if m.Closed == nil {
			m.Closed = ui.NewSet[string]()
		}
		m.Closed.Set(key, !open)
	} else {
		if m.Expanded == nil {
			m.Expanded = ui.NewSet[string]()
		}
		m.Expanded.Set(key, open)
	}
	return open
}

// setOpen 设置分组展开状态，缺省时创建。
func (m *treeModel) setOpen(key string, open bool) { m.setOpenDefault(key, open, false) }

// setOpenDefault 设置分组展开状态；默认展开的分组写入 Closed 集合。
func (m *treeModel) setOpenDefault(key string, open, def bool) {
	if def {
		if m.Closed == nil {
			m.Closed = ui.NewSet[string]()
		}
		m.Closed.Set(key, !open)
		return
	}
	if m.Expanded == nil {
		m.Expanded = ui.NewSet[string]()
	}
	m.Expanded.Set(key, open)
}

// setData 替换全部对象缓存（重载/测试用）。
func (m *treeModel) setData(v map[string]map[engine.ObjectKind][]engine.DBObject) {
	m.update(func(st *treeState) { st.Data = v })
}

// setDataAt 替换某个 base 的对象缓存。
func (m *treeModel) setDataAt(base string, v map[engine.ObjectKind][]engine.DBObject) {
	m.update(func(st *treeState) { st.Data[base] = v })
}

// setCountsAt 替换某个 base 的计数。
func (m *treeModel) setCountsAt(base string, v map[engine.ObjectKind]int) {
	m.update(func(st *treeState) { st.Counts[base] = v })
}

// schemaNodeKey 是对象树里一个 schema/库节点的稳定键。
func schemaNodeKey(connID, schema string) string { return connID + "|" + schema + "|schema" }

// objects 返回某 schema 下某类型的已加载对象。
func (m *treeModel) objects(base string, kind engine.ObjectKind) []engine.DBObject {
	if byKind := m.data()[base]; byKind != nil {
		return byKind[kind]
	}
	return nil
}

// countOf 返回某组的总数；ok=false 表示未知（仍在加载或驱动不支持计数）。
func (m *treeModel) countOf(base string, kind engine.ObjectKind) (int, bool) {
	mCounts, ok := m.counts()[base]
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
