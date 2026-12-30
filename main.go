package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"hash/fnv"
	"io"
	"log"
	"os"
	"path/filepath"
	"runtime"
	"runtime/debug"
	"strconv"
	"strings"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/plugins/updater"
	mygoUI "github.com/egoist/mygo/ui"

	"db-g/app"
	"db-g/assets"
	_ "db-g/driver/clickhouse"
	_ "db-g/driver/mysql"
	_ "db-g/driver/postgres"
	_ "db-g/driver/redis"
	_ "db-g/driver/rqlite"
	_ "db-g/driver/sqlite"
	"db-g/mcp"
	"db-g/ui"
)

var appIconPNG = assets.IconPNG

// stringList 是可重复的字符串参数（-o a.sql -o b.sql）。
type stringList []string

func (s *stringList) String() string { return strings.Join(*s, ",") }
func (s *stringList) Set(v string) error {
	*s = append(*s, v)
	return nil
}

// secondLaunch 是一个第二实例转发来的命令行。
type secondLaunch struct {
	args []string
	dir  string
}

// filterOpenFiles 检查 -o 指定的 SQL 文件；不可用的文件把原因打印到 errOut。
// 返回可打开的规范化绝对路径。
func filterOpenFiles(files []string, errOut io.Writer) []string {
	valid := make([]string, 0, len(files))
	for _, raw := range files {
		norm, err := app.CheckExternalSQL(raw)
		if err != nil {
			fmt.Fprintf(errOut, "db-g: %s: %v\n", raw, err)
			continue
		}
		valid = append(valid, norm)
	}
	return valid
}

// openLaunchArgs 生成后台子进程与第二实例转发的参数：只保留数据目录与有效的 -o。
func openLaunchArgs(configPath string, files []string) []string {
	args := make([]string, 0, 2+len(files)*2)
	if configPath != "" {
		args = append(args, "--config-path", configPath)
	}
	for _, p := range files {
		args = append(args, "-o", p)
	}
	return args
}

// openPathsFromArgs 解析第二实例转发来的参数，并把相对路径改到它启动时的工作目录。
func openPathsFromArgs(args []string, workingDir string) []string {
	fs := flag.NewFlagSet("db-g", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	var files stringList
	fs.Var(&files, "o", "")
	if err := fs.Parse(args); err != nil {
		return nil
	}
	for i, p := range files {
		if !filepath.IsAbs(p) {
			files[i] = filepath.Join(workingDir, p)
		}
	}
	return files
}

// applyGTKA11Y turns GTK's accessibility bridge off when the debug setting
// asks for it. GTK reads GTK_A11Y before the first window, so it applies on
// the next launch; an explicit environment value wins.
func applyGTKA11Y(disable bool) {
	if runtime.GOOS != "linux" || !disable || os.Getenv("GTK_A11Y") != "" {
		return
	}
	_ = os.Setenv("GTK_A11Y", "none")
}

// applySoftwareRender turns mygo's GPU renderer off when the appearance
// setting asks for it. mygo reads MYGO_GPU when it makes the first frame's
// renderer, so setting it before Run is enough; the choice applies on the
// next launch, as a window keeps the renderer it made.
func applySoftwareRender(software bool) {
	if software {
		_ = os.Setenv("MYGO_GPU", "0")
	}
}

// applyDevRenderer keeps the developer inspector usable on Linux: opening it
// under GTK's Vulkan renderer loses the device (VK_ERROR_DEVICE_LOST) and
// freezes the app. Development builds draw with OpenGL instead, unless the
// user chose a renderer or software rendering. Release builds keep mygo's
// defaults (and have the inspector off).
func applyDevRenderer(software bool) {
	if runtime.GOOS != "linux" || app.ReleaseBuild() || software {
		return
	}
	if os.Getenv("GSK_RENDERER") != "" || os.Getenv("GDK_DISABLE") != "" || os.Getenv("GDK_DEBUG") != "" {
		return
	}
	switch os.Getenv("MYGO_GPU") {
	case "0", "1":
		return
	}
	_ = os.Setenv("GSK_RENDERER", "gl")
}

// nvidiaDriverPresent 报告本机是否加载了 NVIDIA 的驱动。
func nvidiaDriverPresent() bool {
	for _, p := range []string{"/sys/module/nvidia", "/proc/driver/nvidia/version"} {
		if _, err := os.Stat(p); err == nil {
			return true
		}
	}
	return false
}

// nvidiaMinVulkan13 是第一个支持 Vulkan 1.3 的 NVIDIA 驱动系列；mygo 的
// Linux 渲染器需要 1.3。更旧的驱动会把 Vulkan 栈（约 100 MB）加载进来后
// 仍然退回 CPU 光栅化，所以自动模式直接跳过这次尝试。
const nvidiaMinVulkan13 = 510

// nvidiaDriverMajor 读取 NVIDIA 驱动的版本号主版本（470.256.02 → 470）。
func nvidiaDriverMajor() (int, bool) {
	for _, p := range []string{"/sys/module/nvidia/version", "/proc/driver/nvidia/version"} {
		data, err := os.ReadFile(p)
		if err != nil {
			continue
		}
		if major, ok := parseDriverMajor(string(data)); ok {
			return major, true
		}
	}
	return 0, false
}

// parseDriverMajor 从驱动版本文本里取第一个 x.y 形式的版本主号。
func parseDriverMajor(text string) (int, bool) {
	for _, field := range strings.Fields(text) {
		head, _, ok := strings.Cut(field, ".")
		if !ok {
			continue
		}
		major, err := strconv.Atoi(head)
		if err == nil {
			return major, true
		}
	}
	return 0, false
}

// autoSoftwareRenderer 报告「自动」模式是否该用 CPU 光栅化。只在 Linux 上
// 针对无法运行 mygo Vulkan 渲染器的旧 NVIDIA 驱动降级；显式设置 MYGO_GPU
// 或渲染方式时不参与。
func autoSoftwareRenderer() bool {
	if runtime.GOOS != "linux" {
		return false
	}
	switch os.Getenv("MYGO_GPU") {
	case "0":
		return true
	case "1":
		return false
	}
	major, ok := nvidiaDriverMajor()
	return ok && major < nvidiaMinVulkan13
}

// resolveSoftwareRenderer 把外观设置里的渲染方式解析成实际选择；auto 交给
// 平台探测，显式 GPU/软件设置优先。
func resolveSoftwareRenderer(renderer string, auto bool) bool {
	switch renderer {
	case app.RendererSoftware:
		return true
	case app.RendererGPU:
		return false
	default:
		return auto
	}
}

// tuneMemory 收紧 Go 的堆目标：大结果集下 GOGC=100 会把活堆翻倍保留在
// 内存里；50% 只多花百分之几的 GC 时间。GOMEMLIMIT 兜住极端情况。
// 环境变量 GOGC / GOMEMLIMIT 已设置时尊重用户选择。
func tuneMemory() {
	if os.Getenv("GOGC") == "" {
		debug.SetGCPercent(50)
	}
	if os.Getenv("GOMEMLIMIT") == "" {
		debug.SetMemoryLimit(512 << 20)
	}
}

// applyVulkanSyncFile picks how mygo's Vulkan renderer presents on Linux.
// Sync-file presentation hands a frame to the compositor as it is
// submitted; on NVIDIA's driver it reads the buffer before the GPU drew
// it, so rows of a scrolled editor come out blank, flicker as buffers are
// presented, and a window greys out until the pointer damages it. Waiting
// for the frame's fence draws every frame whole, at a few milliseconds
// per frame. An explicit MYGO_VULKAN_SYNC_FILE setting and software
// rendering win over the setting.
func applyVulkanSyncFile(software bool, present string) {
	if runtime.GOOS != "linux" || software || os.Getenv("MYGO_VULKAN_SYNC_FILE") != "" {
		return
	}
	switch present {
	case app.VulkanPresentFence:
		_ = os.Setenv("MYGO_VULKAN_SYNC_FILE", "0")
	case app.VulkanPresentSyncFile:
		_ = os.Setenv("MYGO_VULKAN_SYNC_FILE", "1")
	default: // auto: NVIDIA's driver needs the fence wait.
		if nvidiaDriverPresent() {
			_ = os.Setenv("MYGO_VULKAN_SYNC_FILE", "0")
		}
	}
}

// windowVisible 报告保存的窗口位置是否仍落在某块屏幕的工作区内，
// 避免显示器拔掉后把窗口恢复到屏幕外。
func windowVisible(st mygo.WindowState) bool {
	for _, d := range mygo.Screen.Displays() {
		wa := d.WorkArea
		if st.X < wa.X+wa.Width && st.X+st.Width > wa.X &&
			st.Y < wa.Y+wa.Height && st.Y+st.Height > wa.Y {
			return true
		}
	}
	return false
}

// runMCPBridge 是只支持 stdio 的 MCP 客户端的薄转发入口；真正的 server 仍在 GUI 进程里。
func runMCPBridge(args []string) error {
	fs := flag.NewFlagSet("db-g mcp-bridge", flag.ContinueOnError)
	fs.SetOutput(os.Stderr)
	configPath := fs.String("config-path", "", "使用指定的数据目录（读取 mcp.json 与 secret.key）")
	url := fs.String("url", "", "覆盖 MCP HTTP endpoint（默认读 mcp.json 的端口）")
	token := fs.String("token", "", "覆盖 Bearer token（默认读 mcp.json 的加密令牌）")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if err := app.SetConfigDir(*configPath); err != nil {
		return err
	}
	opts := mcp.BridgeOptions{URL: *url, Token: *token, Version: app.Version()}
	if strings.TrimSpace(opts.URL) == "" || strings.TrimSpace(opts.Token) == "" {
		prefs, warn := bridgePrefs()
		if warn != "" {
			fmt.Fprintln(os.Stderr, "db-g mcp-bridge:", warn)
		}
		if strings.TrimSpace(opts.URL) == "" {
			if !prefs.Enabled {
				return errors.New("MCP server is disabled in settings")
			}
			opts.URL = mcp.BridgeURL(prefs.Port)
		}
		if strings.TrimSpace(opts.Token) == "" {
			opts.Token = prefs.Token
		}
	}
	if strings.TrimSpace(opts.Token) == "" {
		return errors.New("MCP token is empty; enable MCP in db-g settings")
	}
	return mcp.RunBridge(context.Background(), opts, os.Stdin, os.Stdout)
}

func bridgePrefs() (app.MCPPrefs, string) {
	vault, err := app.LoadVaultExisting(app.DefaultStorePath())
	if err != nil {
		return app.DefaultMCPPrefs(), "read secret.key: " + err.Error()
	}
	return app.LoadMCPPrefs(app.DefaultMCPPrefsPath(), vault)
}

func main() {
	startedAt := time.Now()
	tuneMemory()
	if len(os.Args) > 1 && os.Args[1] == "mcp-bridge" {
		if err := runMCPBridge(os.Args[2:]); err != nil {
			if errors.Is(err, flag.ErrHelp) {
				return
			}
			fmt.Fprintln(os.Stderr, "db-g mcp-bridge:", err)
			os.Exit(1)
		}
		return
	}
	showVersion := flag.Bool("version", false, "打印版本号后退出")
	perfUI := flag.Bool("perf-ui", false, "跑真实窗口渲染压测后退出（需要图形环境）")
	perfDuration := flag.Duration("perf-duration", 10*time.Second, "perf-ui 每个交互场景的测量时长（不含 1.5 秒预热）")
	configPath := flag.String("config-path", "", "使用指定的数据目录（连接、控制台、历史、日志等）")
	var openFiles stringList
	flag.Var(&openFiles, "o", "打开 SQL 文件（等价于拖入窗口，可重复）")
	flag.Parse()
	if err := app.SetConfigDir(*configPath); err != nil {
		log.Fatalf("--config-path: %v", err)
	}
	if *showVersion {
		fmt.Println(app.DisplayName, app.Version())
		return
	}
	if *perfUI {
		if err := ui.RunWindowPerf(ui.WindowPerfOptions{Duration: *perfDuration, StartedAt: startedAt}); err != nil {
			log.Fatal(err)
		}
		return
	}
	// 开发构建用独立的应用名，避免和正式安装版共用单实例锁/IPC。
	if !app.ReleaseBuild() {
		mygo.App.SetName("db-g.dev")
	}
	// 自定义数据目录时再按目录派生应用名：同一目录仍共享单实例，
	// 但可以同时开一个默认目录实例和一个全新数据目录实例做调试。
	if app.ConfigDirOverridden() {
		h := fnv.New32a()
		_, _ = h.Write([]byte(app.AppConfigDir()))
		mygo.App.SetName(fmt.Sprintf("%s.debug-%08x", mygo.App.Name(), h.Sum32()))
	}
	// -o 先检查文件：不在就只在终端报错，不唤起已有窗口，也不创建新窗口。
	if len(openFiles) > 0 {
		valid := filterOpenFiles(openFiles, os.Stderr)
		if len(valid) == 0 {
			os.Exit(1)
		}
		openFiles = stringList(valid)
		os.Args = append([]string{os.Args[0]}, openLaunchArgs(*configPath, valid)...)
		// 没有主窗口在运行时会新建窗口：脱离当前终端会话放到后台，
		// 关掉终端不会把 GUI 一起带走。
		if os.Getenv(detachedEnv) == "" {
			if err := detachLaunch(os.Args[1:]); err != nil {
				fmt.Fprintln(os.Stderr, "db-g: 后台启动失败，改为前台运行：", err)
			} else {
				return
			}
		}
	}
	// 已有实例时把本次命令行交给它，由它打开 SQL；本进程直接退出。
	if !mygo.App.RequestSingleInstanceLock() {
		return
	}
	// 先把第二实例的参数收下来；root 建好前到达的请求排队，之后再处理。
	var (
		secondHandler func([]string, string)
		secondPending []secondLaunch
	)
	mygo.App.OnSecondInstance(func(args []string, workingDir string) {
		if secondHandler != nil {
			secondHandler(args, workingDir)
			return
		}
		secondPending = append(secondPending, secondLaunch{args: args, dir: workingDir})
	})
	if err := app.InitLogs(app.DefaultLogDir()); err != nil {
		log.Printf("日志初始化失败: %v", err)
	}
	defer app.CloseLogs()
	logPrefs, logWarn := app.LoadLogPrefs(app.DefaultLogPrefsPath())
	if logWarn != "" {
		app.LogWarn("startup", "load log prefs failed", "err", logWarn)
	}
	app.SetDebugLogs(logPrefs.Debug)
	if app.DebugEnabled() {
		app.LogDebug("startup", "debug logging enabled")
	}
	// 界面语言：locale.json 优先（"" = 跟随系统），在开窗前交给 mygo，控件与更新弹窗都跟随。
	localePrefs, localeWarn := app.LoadLocalePrefs(app.DefaultLocalePrefsPath())
	if localeWarn != "" {
		app.LogWarn("startup", "load locale prefs failed", "err", localeWarn)
	}
	mygo.App.SetLocale(localePrefs.Locale)
	// 原生更新窗口，不依赖 WebView；开发构建会自动报告更新不可用。
	mygo.Use(updater.Plugin)
	// 主窗口的位置/大小记在配置目录；和连接库一样区分发布/开发构建。
	windowStates := windowStateStore{path: filepath.Join(app.AppConfigDir(), "window-state.json")}
	mygo.App.SetWindowStateStore(windowStates)
	app.LogInfo("startup", "db-g start", "config", app.DefaultStorePath(), "log_dir", app.DefaultLogDir())

	pluginSvc := app.NewPluginService(app.AppConfigDir(), app.Version())
	if err := pluginSvc.Start(); err != nil {
		app.LogWarn("plugin", "start plugins failed", "err", err.Error())
	}
	defer pluginSvc.Close()

	r := ui.NewRoot()
	r.SetPluginService(pluginSvc)
	r.SetWindowStateStore(windowStates)
	secondHandler = func(args []string, workingDir string) {
		r.FocusWindow()
		if paths := openPathsFromArgs(args, workingDir); len(paths) > 0 {
			r.OpenSQLFiles(paths)
		}
	}
	for _, msg := range secondPending {
		secondHandler(msg.args, msg.dir)
	}
	secondPending = nil
	r.SetAppIconPNG(appIconPNG)
	themePrefs, _ := app.LoadThemePrefs(app.DefaultThemePrefsPath())
	software := resolveSoftwareRenderer(themePrefs.Renderer, autoSoftwareRenderer())
	applySoftwareRender(software)
	applyDevRenderer(software)
	applyVulkanSyncFile(software, themePrefs.VulkanPresent)
	applyGTKA11Y(themePrefs.DisableA11Y)
	mygo.App.WhenReady(func() {
		win := mygo.NewWindow(mygo.WindowOptions{
			Title:     app.DisplayName,
			Width:     1280,
			Height:    800,
			StateKey:  "main",
			Content:   mygoUI.View(r.View),
			Frameless: true,
			// Linux 只在透明窗口上由原生 UI 把每帧裁到圆角；不透明窗口的
			// 直角由窗口管理器决定，GTK 无边框窗口通常保持直角。
			Transparent:     true,
			CornerRadius:    themePrefs.Radius,
			BackgroundColor: ui.WindowBackgroundColor(themePrefs),
		})
		if err := win.SetIcon(appIconPNG); err != nil {
			app.LogWarn("startup", "set window icon failed", "err", err.Error())
		}
		if mygo.App.Dock != nil {
			_ = mygo.App.Dock.SetIcon(appIconPNG)
		}
		r.Attach(win)
		// mygo 在 X11 上恢复尺寸但不恢复位置：按保存的普通状态再定位一次。
		if st, ok := windowStates.MainState(); ok && !st.Maximized && !st.FullScreen && windowVisible(st) {
			win.SetPosition(st.X, st.Y)
		}
		if len(openFiles) > 0 {
			r.OpenSQLFiles(openFiles)
		}
	})
	if err := mygo.App.Run(); err != nil {
		log.Fatal(err)
	}
	r.FlushAll()
}
