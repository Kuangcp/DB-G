package ui

import (
	"testing"

	"github.com/egoist/mygo/ui"

	"db-g/locales"
)

func TestConnFormLeftRightNav(t *testing.T) {
	a := newSidebarRoot(t)
	tt := newRootTester(t, a, 1400, 900)
	tt.Frame()
	if err := tt.Click("新建连接"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	for _, label := range []string{"SQLite", "MySQL", "PostgreSQL", "ClickHouse"} {
		if !tt.HasText(label) {
			t.Fatalf("kind nav missing %q: %q", label, tt.Texts())
		}
	}
	if err := tt.Click("PostgreSQL"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if a.connForm.Kind != "postgres" {
		t.Fatalf("kind: %q", a.connForm.Kind)
	}
	if a.connForm.Port.Get() != "5432" {
		t.Fatalf("default port must follow the kind: %q", a.connForm.Port.Get())
	}
	if !tt.HasText("PostgreSQL 连接") {
		t.Fatalf("right pane title missing: %q", tt.Texts())
	}
	// 切到 ClickHouse：端口仍跟随新默认值
	if err := tt.Click("ClickHouse"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if a.connForm.Port.Get() != "9000" {
		t.Fatalf("clickhouse default port: %q", a.connForm.Port.Get())
	}
}

func TestConnPasswordEyeTogglesPlaintext(t *testing.T) {
	a := newSidebarRoot(t)
	a.openNewConnForm("")
	a.connForm.Kind = "mysql"
	a.connForm.Pass.Set("s3cret")
	tt := newRootTester(t, a, 1400, 800)
	tt.Frame()
	if a.connForm.ShowPass {
		t.Fatal("密码默认应隐藏")
	}
	eye, ok := tt.Find(locales.ConnFormShowPassword())
	if !ok {
		t.Fatalf("eye button missing: %q", tt.Texts())
	}
	pw, ok := tt.AccessByRole(ui.RoleTextField, locales.ConnFormPassword())
	if !ok {
		t.Fatalf("password field missing: %q", tt.Texts())
	}
	if eye.Y < pw.Bounds.Y || eye.Y+eye.H > pw.Bounds.Y+pw.Bounds.H ||
		eye.X < pw.Bounds.X || eye.X+eye.W > pw.Bounds.X+pw.Bounds.W {
		t.Fatalf("eye not inside password field: eye=%v field=%v", eye, pw.Bounds)
	}
	user, ok := tt.AccessByRole(ui.RoleTextField, locales.ConnFormUser())
	if !ok {
		t.Fatalf("user field missing: %q", tt.Texts())
	}
	// 密码框内部右侧保留眼睛按钮的空间，可访问宽度略小；外框两列等宽。
	if pw.Bounds.W < user.Bounds.W*0.9 || pw.Bounds.W > user.Bounds.W {
		t.Fatalf("user/password widths should match: user=%v password=%v", user.Bounds, pw.Bounds)
	}
	if err := tt.Click(locales.ConnFormShowPassword()); err != nil {
		t.Fatalf("密码框右侧应有显示密码按钮: %v", err)
	}
	tt.Frame()
	if !a.connForm.ShowPass {
		t.Fatal("点击眼睛后应显示明文")
	}
	if err := tt.Click(locales.ConnFormHidePassword()); err != nil {
		t.Fatalf("显示后按钮应变为隐藏密码: %v", err)
	}
	tt.Frame()
	if a.connForm.ShowPass {
		t.Fatal("再次点击后应恢复隐藏")
	}
}

// TLS 是所有网络数据源的通用连接选项；本地 SQLite 不显示。
func TestConnFormTLSFields(t *testing.T) {
	a := newSidebarRoot(t)
	tt := newRootTester(t, a, 1400, 900)
	tt.Frame()
	if err := tt.Click("新建连接"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if tt.HasText(locales.ConnFormSSL()) {
		t.Fatal("sqlite must not show TLS options")
	}
	if err := tt.Click("PostgreSQL"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if a.connForm.TLSOpen {
		t.Fatal("TLS section must start collapsed")
	}
	if tt.HasText(locales.ConnFormSSL()) || tt.HasText(locales.ConnFormSSLInsecure()) {
		t.Fatal("collapsed TLS section must hide its fields")
	}
	if !tt.HasText(locales.ConnFormSSLSection()) {
		t.Fatalf("TLS section header missing: %q", tt.Texts())
	}
	if err := tt.Click(locales.ConnFormSSLSection()); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	for _, label := range []string{locales.ConnFormSSL(), locales.ConnFormSSLInsecure()} {
		if !tt.HasText(label) {
			t.Fatalf("postgres TLS option missing after expand %q: %q", label, tt.Texts())
		}
	}
	if err := tt.Click("rqlite"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if a.connForm.Kind != "rqlite" || a.connForm.Port.Get() != "4001" {
		t.Fatalf("rqlite form: kind=%q port=%q", a.connForm.Kind, a.connForm.Port.Get())
	}
	if tt.HasText(locales.ConnFormDatabase()) {
		t.Fatal("rqlite has a single database; DB input must be hidden")
	}
	if !tt.HasText(locales.ConnFormSSL()) {
		t.Fatal("rqlite must show TLS options")
	}
}

func TestConnFormTLSProfile(t *testing.T) {
	a := newSidebarRoot(t)
	a.connForm.Kind = "rqlite"
	a.connForm.Name.Set("dev")
	a.connForm.Host.Set("localhost")
	a.connForm.Port.Set("4001")
	a.connForm.TLS.Set(true)
	a.connForm.TLSCA.Set("/tmp/ca.pem")
	a.connForm.TLSInsecure.Set(true)
	p, err := a.connFormProfile()
	if err != nil {
		t.Fatal(err)
	}
	if !p.TLS || p.TLSCA != "/tmp/ca.pem" || !p.TLSInsecure {
		t.Fatalf("profile TLS: %+v", p)
	}
	ep := engineProfile(p)
	if !ep.TLS || ep.TLSCA != "/tmp/ca.pem" || !ep.TLSInsecure {
		t.Fatalf("engine profile TLS: %+v", ep)
	}
}

// 新建连接的类型顺序：rqlite 紧跟 SQLite，避免排在 ClickHouse 之后。
func TestConnKindOrder(t *testing.T) {
	var kinds []string
	for _, m := range connKindMetas() {
		kinds = append(kinds, m.Kind)
	}
	want := []string{
		"sqlite", "rqlite", "mysql", "mariadb", "tidb",
		"postgres", "timescaledb", "neon", "supabase", "clickhouse",
	}
	if len(kinds) < len(want) {
		t.Fatalf("kinds: %v", kinds)
	}
	for i, k := range want {
		if kinds[i] != k {
			t.Fatalf("kind order = %v, want prefix %v", kinds, want)
		}
	}
}

func TestParamsPlaceholderFamilies(t *testing.T) {
	cases := map[string]string{
		"mysql":       locales.ParamsMySQL(),
		"mariadb":     locales.ParamsMySQL(),
		"tidb":        locales.ParamsMySQL(),
		"postgres":    locales.ParamsPostgres(),
		"timescaledb": locales.ParamsPostgres(),
		"neon":        locales.ParamsPostgres(),
		"supabase":    locales.ParamsPostgres(),
		"clickhouse":  locales.ParamsClickHouse(),
		"rqlite":      locales.ParamsRqlite(),
		"redis":       locales.ParamsRedis(),
	}
	for kind, want := range cases {
		if got := paramsPlaceholder(kind); got != want {
			t.Errorf("paramsPlaceholder(%q) = %q, want %q", kind, got, want)
		}
	}
}

func TestConnFormSaveButtonStaysInsideWindow(t *testing.T) {
	a := newSidebarRoot(t)
	tt := newRootTester(t, a, 1280, 800)
	tt.Frame()
	if err := tt.Click("新建连接"); err != nil {
		t.Fatal(err)
	}
	if err := tt.Click("PostgreSQL"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	check := func() {
		t.Helper()
		save, ok := tt.Find(locales.CommonSave())
		if !ok {
			t.Fatalf("save button missing: %q", tt.Texts())
		}
		if save.Y < 0 || save.Y+save.H > 800 {
			t.Fatalf("save button outside window: y=%v h=%v", save.Y, save.H)
		}
	}
	check()
	if err := tt.Click(locales.ConnFormSSLSection()); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	check()
}

// 「位置」下拉与名称输入框同一行，且在名称左侧：省下一行垂直空间。
func TestConnFormLocationBesideName(t *testing.T) {
	a := newSidebarRoot(t)
	if _, err := a.store.AddFolder("生产", ""); err != nil {
		t.Fatal(err)
	}
	tt := newRootTester(t, a, 1400, 800)
	tt.Frame()
	if err := tt.Click("新建连接"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	// 位置选择器只是控件（不再画「位置」文字），按无障碍标签找。
	loc, ok := tt.AccessByRole(ui.RolePopUpButton, locales.ConnFormLocation())
	if !ok {
		t.Fatalf("找不到位置选择器: %v", tt.Texts())
	}
	name, ok := tt.AccessByRole(ui.RoleTextField, locales.ConnFormName())
	if !ok {
		t.Fatalf("找不到名称输入框: %v", tt.Texts())
	}
	if dy := loc.Bounds.Y - name.Bounds.Y; dy < -8 || dy > 8 {
		t.Fatalf("位置应与名称同一行: loc.y=%v name.y=%v", loc.Bounds.Y, name.Bounds.Y)
	}
	if loc.Bounds.X+loc.Bounds.W > name.Bounds.X {
		t.Fatalf("位置应在名称左侧: loc=[%v,%v] name.x=%v",
			loc.Bounds.X, loc.Bounds.X+loc.Bounds.W, name.Bounds.X)
	}
	// 表单列的左缘：其他输入框的 X。选择器贴着左缘，说明前面没有「位置」文字。
	colLeft := float32(1 << 30)
	for _, info := range tt.AccessAll() {
		if (info.Role == ui.RoleTextField || info.Role == ui.RoleComboBox) && info.Bounds.X < colLeft {
			colLeft = info.Bounds.X
		}
	}
	if diff := loc.Bounds.X - colLeft; diff < -1 || diff > 1 {
		t.Fatalf("「位置」文字应已移除，选择器应贴着左缘: loc.x=%v column.x=%v", loc.Bounds.X, colLeft)
	}
}

// TLS 展开的内容要整体右缩进，和标题（箭头+文字）对齐，视觉上归属这一组。
func TestConnFormTLSContentIndented(t *testing.T) {
	a := newSidebarRoot(t)
	tt := newRootTester(t, a, 1400, 900)
	tt.Frame()
	if err := tt.Click("新建连接"); err != nil {
		t.Fatal(err)
	}
	if err := tt.Click("PostgreSQL"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	header, ok := tt.Find(locales.ConnFormSSLSection())
	if !ok {
		t.Fatalf("TLS header missing: %q", tt.Texts())
	}
	if err := tt.Click(locales.ConnFormSSLSection()); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	tls, ok := tt.Find(locales.ConnFormSSL())
	if !ok {
		t.Fatalf("TLS checkbox missing: %q", tt.Texts())
	}
	caX := float32(-1)
	for _, info := range tt.AccessAll() {
		if info.Role == ui.RoleTextField && info.Placeholder == locales.ConnFormSSLCAPlaceholder() {
			caX = info.Bounds.X
		}
	}
	if caX < 0 {
		t.Fatalf("CA input missing: %q", tt.Texts())
	}
	if tls.X <= header.X {
		t.Fatalf("TLS 勾选框应缩进到标题右侧: header.x=%v tls.x=%v", header.X, tls.X)
	}
	if caX <= header.X {
		t.Fatalf("CA 输入框应缩进到标题右侧: header.x=%v ca.x=%v", header.X, caX)
	}
	// 与表单最左输入框比：缩进后明显更靠右。
	colLeft := float32(1 << 30)
	for _, info := range tt.AccessAll() {
		if (info.Role == ui.RoleTextField || info.Role == ui.RoleComboBox) && info.Bounds.X < colLeft {
			colLeft = info.Bounds.X
		}
	}
	if caX-colLeft < 4 {
		t.Fatalf("TLS 内容应比表单左缘缩进: ca.x=%v column.x=%v", caX, colLeft)
	}
}

func TestConnEditModalOpens(t *testing.T) {
	a := newSidebarRoot(t)
	p := seedConsoleConn(t, a, "订单库")
	a.openConnEdit(p)
	tt := newRootTester(t, a, 1400, 800)
	tt.Frame()
	if !a.connForm.OpenSig.Peek() {
		t.Fatal("edit modal signal not set")
	}
	want := locales.ConnFormTitle(kindLabel(p.Kind))
	if !tt.HasText(want) {
		t.Fatalf("edit modal missing %q: %q", want, tt.Texts())
	}
}
