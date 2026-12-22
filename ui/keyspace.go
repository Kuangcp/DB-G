package ui

import (
	"context"
	"fmt"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"db-g/app"
	"db-g/engine"
	"db-g/locales"
)

const (
	keyspacePageSize = 200
	keyspaceMaxKeys  = 5000
	// keyspaceFullExpandMax：匹配键不超过这个数时虚拟文件夹整棵默认展开，
	// 搜索完直接看到键，不必逐级点击。
	keyspaceFullExpandMax = 10
	// keyspaceExpandLevels：匹配键更多时默认只展开前几级文件夹，
	// 既不只剩 root 层级，也不把上千个键一次铺开。
	keyspaceExpandLevels = 2
)

type keyNode struct {
	name    string
	path    string
	folders map[string]*keyNode
	keys    []engine.KeyInfo
	count   int
}

func newKeyNode(name, path string) *keyNode {
	return &keyNode{name: name, path: path, folders: map[string]*keyNode{}}
}

// insert 把键增量挂进前缀树；调用方已按 key 去重。
func (n *keyNode) insert(k engine.KeyInfo, sep string) {
	parts := strings.Split(k.Key, sep)
	cur := n
	cur.count++
	for _, part := range parts[:len(parts)-1] {
		child := cur.folders[part]
		if child == nil {
			path := part
			if cur.path != "" {
				path = cur.path + sep + part
			}
			child = newKeyNode(part, path)
			cur.folders[part] = child
		}
		child.count++
		cur = child
	}
	cur.keys = append(cur.keys, k)
}

type keyspaceState struct {
	match      *ui.Signal[string] // 输入框里的模式
	applied    string             // 已提交给 SCAN 的模式
	keys       map[string]engine.KeyInfo
	root       *keyNode
	cursor     string
	done       bool
	loaded     bool
	loading    bool
	roundEmpty bool // 时间预算用完仍未找到匹配键（游标可继续）
	err        string
	seq        uint64

	count        int64
	countKnown   bool
	countLoading bool
	countErr     string
}

func newKeyspaceState() *keyspaceState {
	return &keyspaceState{keys: map[string]engine.KeyInfo{}, root: newKeyNode("", ""), match: ui.NewSignal("")}
}

// keyspaceSep 返回 Redis 键名分隔符；空配置使用默认的冒号。
func keyspaceSep(sep string) string {
	if sep == "" {
		return ":"
	}
	return sep
}

func (st *keyspaceState) add(k engine.KeyInfo, sep string) {
	if _, ok := st.keys[k.Key]; ok {
		return
	}
	st.keys[k.Key] = k
	st.root.insert(k, keyspaceSep(sep))
}

func keyspaceKey(connID, schema string) string { return connID + "|" + schema }

// forgetKeyspace 丢弃一条连接的所有键空间缓存；改键分隔符后下次渲染重新按新规则建树。
func (a *root) forgetKeyspace(connID string) {
	prefix := connID + "|"
	for key := range a.tree.Keyspace {
		if strings.HasPrefix(key, prefix) {
			delete(a.tree.Keyspace, key)
		}
	}
}

func (a *root) keyspaceFor(connID, schema string) *keyspaceState {
	if a.tree.Keyspace == nil {
		a.tree.Keyspace = map[string]*keyspaceState{}
	}
	key := keyspaceKey(connID, schema)
	st := a.tree.Keyspace[key]
	if st == nil {
		st = newKeyspaceState()
		a.tree.Keyspace[key] = st
	}
	return st
}

// keyspaceStat 返回某 DB 的键空间统计快照；found 为 false 表示服务端未列出
// 这个 DB（Redis 的 INFO keyspace 不列空库，含义是 0 个键）。
func (a *root) keyspaceStat(connID, db string) (engine.KeyspaceStat, bool) {
	st, ok := a.tree.KeyspaceStats[keyspaceKey(connID, db)]
	return st, ok
}

// keyspaceStatRow 渲染 DB 节点展开后的基础统计；第一次展开时向会话拉取整条
// 连接的 INFO keyspace，按 DB 缓存到下次刷新。
func (a *root) keyspaceStatRow(p app.ConnProfile, schema string, depth int) {
	if !a.tree.KeyspaceStatsTried[p.ID] && !a.tree.KeyspaceStatsLoading[p.ID] {
		a.deferUI(func() { a.loadKeyspaceStats(p) })
	}
	st, found := a.keyspaceStat(p.ID, schema)
	if !found && !a.tree.KeyspaceStatsTried[p.ID] {
		return
	}
	ttl := "—"
	if st.AvgTTL > 0 {
		ttl = formatMonitorDuration(st.AvgTTL)
	}
	a.treeInfoRow(locales.KeyspaceStats(int(st.Keys), int(st.Expires), ttl), depth, style.Palette.TextMuted)
}

// loadKeyspaceStats 取一次 INFO keyspace 并按 DB 写入缓存；失败只记日志，
// 侧栏仍显示零值统计，下次刷新再取。
func (a *root) loadKeyspaceStats(p app.ConnProfile) {
	if a.tree.KeyspaceStatsTried[p.ID] || a.tree.KeyspaceStatsLoading[p.ID] {
		return
	}
	sess := a.sessionFor(p.ID)
	statter, ok := sess.(engine.KeyspaceStatter)
	if !ok {
		return
	}
	if a.tree.KeyspaceStatsLoading == nil {
		a.tree.KeyspaceStatsLoading = map[string]bool{}
	}
	if a.tree.KeyspaceStatsTried == nil {
		a.tree.KeyspaceStatsTried = map[string]bool{}
	}
	a.tree.KeyspaceStatsLoading[p.ID] = true
	gen := a.tree.Gen
	var (
		stats []engine.KeyspaceStat
		err   error
	)
	a.runBackground(func() {
		ctx, cancel := context.WithTimeout(context.Background(), schemaQueryTimeout)
		defer cancel()
		stats, err = statter.KeyspaceStats(ctx)
	}, func() {
		delete(a.tree.KeyspaceStatsLoading, p.ID)
		a.tree.KeyspaceStatsTried[p.ID] = true
		if gen != a.tree.Gen {
			return
		}
		if err != nil {
			app.LogWarn("catalog", "redis keyspace stats failed", "conn", p.ID, "err", err.Error())
		} else {
			if a.tree.KeyspaceStats == nil {
				a.tree.KeyspaceStats = map[string]engine.KeyspaceStat{}
			}
			for _, st := range stats {
				a.tree.KeyspaceStats[keyspaceKey(p.ID, st.Database)] = st
			}
		}
		a.connChanged()
	})
}

// keyspaceBody 是键空间主体（固定头 + 可滚动树）；测试与单标签渲染直接调用。
// DB 页签里头部固定、只让树滚动，所以拆成 keyspaceHeader/keyspaceTree。
func (a *root) keyspaceBody(p app.ConnProfile, schema string, depth int) {
	ui.Dynamic(func() {
		a.tabs.TempVersion.Get()
		a.keyspaceHeader(p, schema, depth)
		a.keyspaceTree(p, schema, depth)
	})
}

// keyspaceHeader 渲染 MATCH 过滤、键数/加载状态与错误行；固定在滚动区外。
func (a *root) keyspaceHeader(p app.ConnProfile, schema string, depth int) {
	if a.sessionFor(p.ID) == nil {
		return
	}
	st := a.keyspaceFor(p.ID, schema)
	// 视图体只读状态；首次加载排到帧后，由事件回合写回。
	if !st.loaded && !st.loading && st.err == "" {
		a.deferUI(func() { a.loadKeyspace(p, schema, false) })
	}
	if !st.countKnown && !st.countLoading && st.countErr == "" {
		a.deferUI(func() { a.loadKeyCount(p, schema) })
	}

	ui.Row().Style(style.Gap(4), style.Align(style.Center), style.PaddingStart(float32(4+depth*folderIndent))).Children(func() {
		in := ui.TextInput(st.match)
		in.Placeholder(locales.KeyspacePattern())
		in.Style(style.Radius(controlRadius()), style.Width(style.Fill), style.Height(style.Fill))
		in.OnSubmit(func() {
			a.reloadKeyspace(p, schema)
		})
		iconButtonPlain(iconRefresh, locales.KeyspaceRefresh(), style.Palette.TextMuted).OnClick(func() {
			a.reloadKeyspace(p, schema)
		})
	})
	if st.countKnown {
		a.treeInfoRow(locales.KeyspaceApprox(int(st.count)), depth, style.Palette.TextMuted)
	} else if st.countErr != "" {
		a.treeInfoRow(st.countErr, depth, style.Palette.TextMuted)
	}
	if st.loading {
		ui.Row().Style(style.Gap(6), style.Align(style.Center), style.PaddingStart(float32(4+depth*folderIndent))).Children(func() {
			ui.Spinner()
			ui.Text(locales.TreeLoadingMeta()).Style(style.FontSize(11.5), style.TextColor(style.Palette.TextMuted))
		})
	}
	if st.err != "" {
		a.treeInfoRow(st.err, depth, style.Palette.Danger)
	}
}

// keyspaceTree 渲染空态、虚拟文件夹、键列表与加载更多；随左栏滚动。
func (a *root) keyspaceTree(p app.ConnProfile, schema string, depth int) {
	st := a.keyspaceFor(p.ID, schema)

	if st.loaded && len(st.keys) == 0 && st.done && st.err == "" {
		a.treeInfoRow(locales.KeyspaceEmpty(), depth, style.Palette.TextMuted)
	}
	if st.roundEmpty {
		a.treeInfoRow(locales.KeyspaceRoundEmpty(), depth, style.Palette.TextMuted)
	}
	a.keyNodeRows(p, schema, st.root, depth, st.applied, keyspaceAutoExpandLevels(len(st.keys)))
	if len(st.keys) > keyspaceMaxKeys {
		a.treeInfoRow(locales.KeyspaceTooMany(), depth, style.Palette.Warning)
		return
	}
	if st.loaded && !st.done && !st.loading {
		row := a.treeRowBase(locales.KeyspaceLoadMore()).Style(style.PaddingStart(float32(4 + depth*folderIndent)))
		row.Children(func() {
			ui.Text(locales.KeyspaceLoadMore()).Style(style.SingleLine(true))
			ui.Spacer()
			ui.Text(strconv.Itoa(len(st.keys))).Style(style.FontSize(11), style.TextColor(style.Palette.TextMuted))
		})
		row.OnClick(func() {
			a.loadKeyspace(p, schema, false)
		})
	}
}

// keyspaceAutoExpandLevels 返回虚拟文件夹默认展开的层数；0 表示整棵展开。
// 匹配键很少时用户就是要直接看到它们；命中很多时只展开前两级，
// 避免一次渲染上千行，同时不至于只看到 root 层级、要点很多次才见到键。
func keyspaceAutoExpandLevels(matched int) int {
	if matched <= keyspaceFullExpandMax {
		return 0
	}
	return keyspaceExpandLevels
}

func (a *root) keyNodeRows(p app.ConnProfile, schema string, n *keyNode, depth int, match string, expand int) {
	sep := keyspaceSep(p.KeySep)
	names := make([]string, 0, len(n.folders))
	for name := range n.folders {
		names = append(names, name)
	}
	sort.Strings(names)
	for _, name := range names {
		child := n.folders[name]
		if a.searchFiltersObjects(p) && !a.keyNodeMatches(child) {
			continue
		}
		if match != "" && match != "*" && !folderHasMatch(child, match) {
			continue
		}
		openKey := "ks|" + p.ID + "|" + schema + "|" + child.path
		defOpen := expand == 0 || strings.Count(child.path, sep)+1 <= expand
		open := a.groupOpen(openKey, defOpen)
		icon := iconFolder
		if open {
			icon = iconFolderOpen
		}
		row := a.treeGroupRow(openKey, name+"/", defOpen, depth, icon, style.Palette.TextMuted, func() {
			ui.Text(strconv.Itoa(child.count)).Style(style.FontSize(11), style.TextColor(style.Palette.TextMuted))
		}, func(bool) { a.tempChanged() })
		_ = row
		if open {
			a.keyNodeRows(p, schema, child, depth+1, match, expand)
		}
	}
	keys := append([]engine.KeyInfo(nil), n.keys...)
	sort.Slice(keys, func(i, j int) bool { return keys[i].Key < keys[j].Key })
	for _, k := range keys {
		if a.searchFiltersObjects(p) && !a.objMatch(k.Key) {
			continue
		}
		a.keyRow(p, schema, k, depth)
	}
}

func (a *root) keyNodeMatches(n *keyNode) bool {
	for _, k := range n.keys {
		if a.objMatch(k.Key) {
			return true
		}
	}
	for _, child := range n.folders {
		if a.keyNodeMatches(child) {
			return true
		}
	}
	return false
}

func folderHasMatch(n *keyNode, match string) bool {
	if match == "" || match == "*" {
		return true
	}
	plain := strings.Trim(match, "*")
	if strings.Contains(n.path, plain) {
		return true
	}
	for _, k := range n.keys {
		if globMatch(match, k.Key) {
			return true
		}
	}
	for _, child := range n.folders {
		if folderHasMatch(child, match) {
			return true
		}
	}
	return false
}

// globMatch 是 Redis MATCH 的常见子集（* / ? / 字符集合不展开，仅用于本地过滤）。
func globMatch(pattern, s string) bool {
	if pattern == "" || pattern == "*" {
		return true
	}
	// 简化实现：先按 * 分段做前后缀匹配；足够过滤已加载的键。
	parts := strings.Split(pattern, "*")
	if len(parts) == 1 {
		return pattern == s
	}
	pos := 0
	for i, part := range parts {
		if part == "" {
			continue
		}
		idx := strings.Index(s[pos:], part)
		if idx < 0 {
			return false
		}
		if i == 0 && idx != 0 {
			return false
		}
		pos += idx + len(part)
	}
	return strings.HasSuffix(s, parts[len(parts)-1])
}

func (a *root) keyRow(p app.ConnProfile, schema string, k engine.KeyInfo, depth int) {
	c := ui.Current()
	selKey := "key|" + p.ID + "|" + schema + "|" + k.Key
	row := a.treeRowBase(k.Key).Style(style.PaddingStart(float32(4 + depth*folderIndent)))
	active := a.tree.Selected == selKey
	if cur := a.activeKeyTab(); cur != nil && cur.connID == p.ID && cur.db == schema && cur.key == k.Key {
		active = true
	}
	if active {
		row.Style(style.Background(style.Palette.Accent.Alpha(0.12)))
	}
	row.Children(func() {
		ui.Icon(iconHash).Style(style.FontSize(14), style.TextColor(style.Palette.TextMuted))
		ui.Text(escapeControlChars(k.Key)).Style(style.SingleLine(true))
		ui.Spacer()
		ui.Text(keyTypeLabel(k.Type)).Style(style.FontSize(10.5), style.TextColor(style.Palette.TextMuted))
		if k.TTL > 0 {
			ui.Text(formatTTL(k.TTL)).Style(style.FontSize(10.5), style.TextColor(style.Palette.Warning)).
				Tooltip(exactTTL(k.TTL))
		}
	})
	row.OnClick(func() {
		a.openKeyTab(p, schema, k.Key)
	})
	row.ContextMenu(func(m *ui.Menu) {
		m.Item(locales.KeyCopy()).OnClick(func() {
			c.WriteClipboard(k.Key)
		})
	})
}

// formatTTL 把键的剩余时间显示成人类可读的紧凑单位：45s、2m、3h、3d。
// Redis 的 TTL 精度是秒；不足 1 秒的活键按 1s 显示，避免显示成 0s。
func formatTTL(d time.Duration) string {
	if d <= 0 {
		return "0s"
	}
	if d < time.Second {
		return "1s"
	}
	switch {
	case d < time.Minute:
		return fmt.Sprintf("%ds", int(d/time.Second))
	case d < time.Hour:
		return fmt.Sprintf("%dm", int(d/time.Minute))
	case d < 24*time.Hour:
		return fmt.Sprintf("%dh", int(d/time.Hour))
	default:
		return fmt.Sprintf("%dd", int(d/(24*time.Hour)))
	}
}

// exactTTL 是 formatTTL 的悬浮提示：保留精确秒数，避免取整后看不到真实剩余时间。
func exactTTL(d time.Duration) string {
	return fmt.Sprintf("%ds", int64(d/time.Second))
}

// escapeControlChars 把不可直接显示的字节转义成 \n/\r/\t/\xNN。
// 非法 UTF-8 按字节转义，保证二进制键名/值也能安全展示；可打印文本原样保留。
func escapeControlChars(s string) string {
	var b strings.Builder
	for i := 0; i < len(s); {
		r, size := utf8.DecodeRuneInString(s[i:])
		if r == utf8.RuneError && size == 1 {
			writeHexByte(&b, s[i])
			i++
			continue
		}
		switch r {
		case '\n':
			b.WriteString(`\n`)
		case '\r':
			b.WriteString(`\r`)
		case '\t':
			b.WriteString(`\t`)
		default:
			if r < 0x20 || r == 0x7f {
				writeHexByte(&b, byte(r))
			} else {
				b.WriteRune(r)
			}
		}
		i += size
	}
	return b.String()
}

func writeHexByte(b *strings.Builder, v byte) {
	const hexDigits = "0123456789abcdef"
	b.WriteString(`\x`)
	b.WriteByte(hexDigits[v>>4])
	b.WriteByte(hexDigits[v&0xf])
}

func keyTypeLabel(typ string) string {
	switch typ {
	case "string":
		return locales.KeyTypeString()
	case "hash":
		return locales.KeyTypeHash()
	case "list":
		return locales.KeyTypeList()
	case "set":
		return locales.KeyTypeSet()
	case "zset":
		return locales.KeyTypeZset()
	case "stream":
		return locales.KeyTypeStream()
	}
	// 模块类型（RedisJSON/TimeSeries/…）保留原始类型名，不伪装成 none。
	if typ == "" {
		return locales.KeyTypeNone()
	}
	return typ
}

// keyspaceMatchPattern 把输入补成 Redis MATCH 模式，语义与 ARDM 一致：
// 输入不含 * 时前后都补（包含匹配，mcp 也能命中 drug-mcp:quota:qa:used）；
// 已显式写 * 的保持原样（mcp* 是前缀、*mcp 是后缀，按用户的写法走）。
func keyspaceMatchPattern(match string) string {
	match = strings.TrimSpace(match)
	if match == "" || strings.Contains(match, "*") {
		return match
	}
	return "*" + match + "*"
}

func (a *root) reloadKeyspace(p app.ConnProfile, schema string) {
	st := a.keyspaceFor(p.ID, schema)
	st.applied = keyspaceMatchPattern(st.match.Peek())
	st.seq++
	st.keys = map[string]engine.KeyInfo{}
	st.root = newKeyNode("", "")
	st.cursor, st.done, st.loaded, st.loading, st.roundEmpty, st.err = "", false, false, false, false, ""
	st.countKnown, st.countErr, st.countLoading = false, "", false
	a.loadKeyspace(p, schema, true)
}

func (a *root) loadKeyspace(p app.ConnProfile, schema string, reset bool) {
	sess := a.sessionFor(p.ID)
	scanner, ok := sess.(engine.KeyScanner)
	if !ok {
		st := a.keyspaceFor(p.ID, schema)
		st.err = locales.TreeUnsupported()
		return
	}
	st := a.keyspaceFor(p.ID, schema)
	if st.loading || (!reset && st.loaded && st.done) {
		return
	}
	if reset {
		st.seq++
		st.keys = map[string]engine.KeyInfo{}
		st.root = newKeyNode("", "")
		st.cursor, st.done, st.loaded, st.roundEmpty, st.err = "", false, false, false, ""
	}
	st.loading = true
	st.roundEmpty = false
	seq := st.seq
	cursor, match := st.cursor, st.applied
	var (
		keys      []engine.KeyInfo
		restarted bool
		err       error
	)
	done := st.done
	a.runBackground(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		// 稀疏 MATCH（大 keyspace 里只有个别匹配键）由驱动在预算内连续 SCAN，
		// 一次调用返回匹配键、游标结束或预算用完，这里不再自己数轮数。
		var page engine.KeyScan
		page, err = scanner.ScanKeys(ctx, schema, cursor, match, keyspacePageSize)
		if err != nil {
			return
		}
		restarted = page.Restarted
		cursor, done = page.Cursor, page.Done
		keys = page.Keys
	}, func() {
		if st.seq != seq {
			return
		}
		st.loading = false
		st.loaded = true
		defer a.tempChanged()
		if err != nil {
			st.err = app.ErrorText(err)
			return
		}
		st.err = ""
		for _, k := range keys {
			st.add(k, p.KeySep)
		}
		st.cursor, st.done = cursor, done
		st.roundEmpty = len(keys) == 0 && !done
		if restarted {
			app.LogWarn("catalog", "redis keyspace restarted", "conn", p.ID, "db", schema)
			a.toastInfo(locales.KeyspaceRestarted())
		}
	})
}

func (a *root) loadKeyCount(p app.ConnProfile, schema string) {
	sess := a.sessionFor(p.ID)
	scanner, ok := sess.(engine.KeyScanner)
	if !ok {
		return
	}
	st := a.keyspaceFor(p.ID, schema)
	if st.countLoading || st.countKnown {
		return
	}
	st.countLoading = true
	seq := st.seq
	var n int64
	var err error
	a.runBackground(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		n, err = scanner.KeyCount(ctx, schema)
	}, func() {
		if st.seq != seq {
			return
		}
		defer a.tempChanged()
		st.countLoading = false
		if err != nil {
			st.countErr = app.ErrorText(err)
			return
		}
		st.count, st.countKnown, st.countErr = n, true, ""
	})
}
