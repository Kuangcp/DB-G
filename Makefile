.PHONY: run build release localRelease install test test-short test-en cross-check staticcheck mod-check fuzz integration integration-duckdb integration-elasticsearch integration-etcd race-check vet gofmt-check gen-check icons i18n-status i18n-check ci perf perf-diff perf-ui duckdb-plugin duckdb-plugin-package duckdb-plugin-windows duckdb-plugin-install elasticsearch-plugin elasticsearch-plugin-package elasticsearch-plugin-install etcd-plugin etcd-plugin-package etcd-plugin-install sqlserver-plugin sqlserver-plugin-package sqlserver-plugin-install oracle-plugin oracle-plugin-package oracle-plugin-install string-plugin string-plugin-package string-plugin-install

# 本机工具链默认 go1.27；CI 用 setup-go 的 go
GO ?= go

# 发布版本号：有 tag 用 tag（v1.0.0），否则 git describe / dev
VERSION ?= $(shell git describe --tags --always --dirty 2>/dev/null || echo dev)
# 开发构建也注入版本号，设置窗口不显示 dev；releaseBuild 不注入 → 数据落在 db-g.dev
DEV_LDFLAGS := -X db-g/app.buildVersion=$(VERSION)
# 发布构建：去掉调试信息与 inspector，mygo 置为 production
RELEASE_FLAGS := -trimpath -buildvcs=false -tags mygo_noinspector
RELEASE_LDFLAGS := -s -w -X db-g/app.buildVersion=$(VERSION) -X db-g/app.releaseBuild=1 -X github.com/egoist/mygo.production=1

# 交互窗口（本机 cgo 链接有 .sframe 问题，统一关掉 cgo）。
# 用 systemd 用户 scope 加 cgroup 限额，避免监控/图表出 bug 时吃满内存；
# 需要临时不限时：make run RUN_LIMIT=
RUN_LIMIT ?= systemd-run --user --scope --quiet \
	-p MemoryHigh=1536M -p MemoryMax=2G -p MemorySwapMax=1G
run:
	$(RUN_LIMIT) env CGO_ENABLED=0 $(GO) run -ldflags "$(DEV_LDFLAGS)" .

runTmp:
	CGO_ENABLED=0 $(GO) run -ldflags "$(DEV_LDFLAGS)" . --config-path "$(D)"


# 分发物就是这个不依赖 cgo 的二进制（mygo 平台层仍动态加载 libc），不做 AppImage/Deb/安装器
build:
	CGO_ENABLED=0 GOOS=linux GOARCH=amd64 $(GO) build $(RELEASE_FLAGS) -ldflags "$(RELEASE_LDFLAGS)"

# 发布产物：安装包 + 签名更新清单（需要 MYGO_UPDATER_PRIVATE_KEY）
release:
	CGO_ENABLED=0 MYGO_LDFLAGS="-X db-g/app.buildVersion=$(VERSION) -X db-g/app.releaseBuild=1 -X db-g/app.updateBuild=1" \
		go tool mygo build -platform linux/amd64,windows/amd64

# 单发布windows平台，临时使用
releaseWindows:
	CGO_ENABLED=0 MYGO_LDFLAGS="-X db-g/app.buildVersion=$(VERSION) -X db-g/app.releaseBuild=1 -X db-g/app.updateBuild=1" \
		go tool mygo build -platform windows/amd64

# 本地发布构建：装到配置目录供自举启动用；version 文件格式与 app.InstallSelf 一致：
# [db-g] / build=10203 / version=1.2.3。build 只取 x.y.z（dev/commit hash 记 0）。
CONFIG_DIR ?= $(if $(XDG_CONFIG_HOME),$(XDG_CONFIG_HOME),$(HOME)/.config)/db-g

# DuckDB sidecar 插件：构建到 dist/plugins，供手工安装或后续插件中心使用。
# 共享库可用 DUCKDB_LIB=/path/to/libduckdb.so 一起复制；否则运行插件的机器需设置
# DUCKDB_LIBRARY_PATH 或使用系统安装的 libduckdb。
DUCKDB_PLUGIN_DIR := plugins/duckdb
PLUGIN_DIRS := plugins/duckdb plugins/elasticsearch plugins/etcd plugins/sqlserver plugins/oracle plugins/string
ELASTICSEARCH_PLUGIN_DIR := plugins/elasticsearch
ELASTICSEARCH_PLUGIN_VERSION ?= 1.2.0
ELASTICSEARCH_PLUGIN_OUT ?= dist/plugins/elasticsearch/$(ELASTICSEARCH_PLUGIN_VERSION)
ETCD_PLUGIN_DIR := plugins/etcd
ETCD_PLUGIN_VERSION ?= 1.2.0
ETCD_PLUGIN_OUT ?= dist/plugins/etcd/$(ETCD_PLUGIN_VERSION)
DUCKDB_PLUGIN_VERSION ?= 1.1.1
DUCKDB_PLUGIN_OUT ?= dist/plugins/duckdb/$(DUCKDB_PLUGIN_VERSION)
DUCKDB_PLUGIN_CONFIG ?= $(if $(XDG_CONFIG_HOME),$(XDG_CONFIG_HOME),$(HOME)/.config)/db-g.dev/plugins/io.db-g.duckdb/$(DUCKDB_PLUGIN_VERSION)
PLUGIN_GOOS := $(shell $(GO) env GOOS)
PLUGIN_GOARCH := $(shell $(GO) env GOARCH)
PLUGIN_EXE := db-g-plugin-duckdb
ifeq ($(PLUGIN_GOOS),windows)
PLUGIN_EXE := db-g-plugin-duckdb.exe
endif
STRING_PLUGIN_DIR := plugins/string
STRING_PLUGIN_VERSION ?= 0.1.0
STRING_PLUGIN_OUT ?= dist/plugins/string/$(STRING_PLUGIN_VERSION)
STRING_PLUGIN_CONFIG ?= $(if $(XDG_CONFIG_HOME),$(XDG_CONFIG_HOME),$(HOME)/.config)/db-g.dev/plugins/io.db-g.string/$(STRING_PLUGIN_VERSION)
PLUGIN_EXE_STRING := db-g-plugin-string
ifeq ($(PLUGIN_GOOS),windows)
PLUGIN_EXE_STRING := db-g-plugin-string.exe
endif
string-plugin:
	@mkdir -p "$(STRING_PLUGIN_OUT)/bin"
	cd $(STRING_PLUGIN_DIR) && CGO_ENABLED=0 GOOS=$(PLUGIN_GOOS) GOARCH=$(PLUGIN_GOARCH) $(GO) build -trimpath -o "$(CURDIR)/$(STRING_PLUGIN_OUT)/bin/$(PLUGIN_EXE_STRING)" .
	cp -f $(STRING_PLUGIN_DIR)/manifest.json "$(STRING_PLUGIN_OUT)/manifest.json"
	@echo "plugin built: $(STRING_PLUGIN_OUT)"
string-plugin-package: string-plugin
	CGO_ENABLED=0 $(GO) run ./tools/pluginpack \
		-in "$(STRING_PLUGIN_OUT)" \
		-out "dist/plugins/string-$(STRING_PLUGIN_VERSION)-$(PLUGIN_GOOS)-$(PLUGIN_GOARCH).dbgp" \
		-target "$(PLUGIN_GOOS)/$(PLUGIN_GOARCH)"
	@echo "plugin package: dist/plugins/string-$(STRING_PLUGIN_VERSION)-$(PLUGIN_GOOS)-$(PLUGIN_GOARCH).dbgp"
string-plugin-install: string-plugin
	@mkdir -p "$(STRING_PLUGIN_CONFIG)"
	cp -Rf "$(STRING_PLUGIN_OUT)/." "$(STRING_PLUGIN_CONFIG)/"
	@printf '{"version":"%s"}' "$(STRING_PLUGIN_VERSION)" > "$(dir $(STRING_PLUGIN_CONFIG))active.json.tmp"
	@chmod 600 "$(dir $(STRING_PLUGIN_CONFIG))active.json.tmp"
	@mv "$(dir $(STRING_PLUGIN_CONFIG))active.json.tmp" "$(dir $(STRING_PLUGIN_CONFIG))active.json"
	@echo "plugin installed & activated: $(STRING_PLUGIN_CONFIG)"
duckdb-plugin:
	@mkdir -p "$(DUCKDB_PLUGIN_OUT)/bin"
	cd $(DUCKDB_PLUGIN_DIR) && CGO_ENABLED=0 GOOS=$(PLUGIN_GOOS) GOARCH=$(PLUGIN_GOARCH) $(GO) build -trimpath -o "$(CURDIR)/$(DUCKDB_PLUGIN_OUT)/bin/$(PLUGIN_EXE)" .
	cp $(DUCKDB_PLUGIN_DIR)/manifest.json "$(DUCKDB_PLUGIN_OUT)/manifest.json"
	@if [ -n "$(DUCKDB_LIB)" ]; then \
		mkdir -p "$(DUCKDB_PLUGIN_OUT)/lib"; \
		cp "$(DUCKDB_LIB)" "$(DUCKDB_PLUGIN_OUT)/lib/"; \
	fi
	@echo "plugin built: $(DUCKDB_PLUGIN_OUT)"

duckdb-plugin-package: duckdb-plugin
	CGO_ENABLED=0 $(GO) run ./tools/pluginpack \
		-in "$(DUCKDB_PLUGIN_OUT)" \
		-out "dist/plugins/duckdb-$(DUCKDB_PLUGIN_VERSION)-$(PLUGIN_GOOS)-$(PLUGIN_GOARCH).dbgp" \
		-target "$(PLUGIN_GOOS)/$(PLUGIN_GOARCH)"
	@echo "plugin package: dist/plugins/duckdb-$(DUCKDB_PLUGIN_VERSION)-$(PLUGIN_GOOS)-$(PLUGIN_GOARCH).dbgp"

duckdb-plugin-windows:
	$(MAKE) duckdb-plugin-package \
		PLUGIN_GOOS=windows PLUGIN_GOARCH=amd64 \
		DUCKDB_PLUGIN_OUT="dist/plugins/duckdb/$(DUCKDB_PLUGIN_VERSION)-windows-amd64"

duckdb-plugin-install: duckdb-plugin
	@mkdir -p "$(DUCKDB_PLUGIN_CONFIG)"
	cp -R "$(DUCKDB_PLUGIN_OUT)/." "$(DUCKDB_PLUGIN_CONFIG)/"
	@printf '{"version":"%s"}' "$(DUCKDB_PLUGIN_VERSION)" > "$(dir $(DUCKDB_PLUGIN_CONFIG))active.json.tmp"
	@chmod 600 "$(dir $(DUCKDB_PLUGIN_CONFIG))active.json.tmp"
	@mv "$(dir $(DUCKDB_PLUGIN_CONFIG))active.json.tmp" "$(dir $(DUCKDB_PLUGIN_CONFIG))active.json"
	@echo "plugin installed & activated: $(DUCKDB_PLUGIN_CONFIG)"

PLUGIN_EXE_ES := db-g-plugin-elasticsearch
ifeq ($(PLUGIN_GOOS),windows)
PLUGIN_EXE_ES := db-g-plugin-elasticsearch.exe
endif
ELASTICSEARCH_PLUGIN_CONFIG ?= $(if $(XDG_CONFIG_HOME),$(XDG_CONFIG_HOME),$(HOME)/.config)/db-g.dev/plugins/io.db-g.elasticsearch/$(ELASTICSEARCH_PLUGIN_VERSION)
elasticsearch-plugin:
	@mkdir -p "$(ELASTICSEARCH_PLUGIN_OUT)/bin"
	cd $(ELASTICSEARCH_PLUGIN_DIR) && CGO_ENABLED=0 GOOS=$(PLUGIN_GOOS) GOARCH=$(PLUGIN_GOARCH) $(GO) build -trimpath -o "$(CURDIR)/$(ELASTICSEARCH_PLUGIN_OUT)/bin/$(PLUGIN_EXE_ES)" .
	cp $(ELASTICSEARCH_PLUGIN_DIR)/manifest.json "$(ELASTICSEARCH_PLUGIN_OUT)/manifest.json"
	@echo "plugin built: $(ELASTICSEARCH_PLUGIN_OUT)"

elasticsearch-plugin-package: elasticsearch-plugin
	CGO_ENABLED=0 $(GO) run ./tools/pluginpack \
		-in "$(ELASTICSEARCH_PLUGIN_OUT)" \
		-out "dist/plugins/elasticsearch-$(ELASTICSEARCH_PLUGIN_VERSION)-$(PLUGIN_GOOS)-$(PLUGIN_GOARCH).dbgp" \
		-target "$(PLUGIN_GOOS)/$(PLUGIN_GOARCH)"
	@echo "plugin package: dist/plugins/elasticsearch-$(ELASTICSEARCH_PLUGIN_VERSION)-$(PLUGIN_GOOS)-$(PLUGIN_GOARCH).dbgp"

elasticsearch-plugin-install: elasticsearch-plugin
	@mkdir -p "$(ELASTICSEARCH_PLUGIN_CONFIG)"
	cp -R "$(ELASTICSEARCH_PLUGIN_OUT)/." "$(ELASTICSEARCH_PLUGIN_CONFIG)/"
	@printf '{"version":"%s"}' "$(ELASTICSEARCH_PLUGIN_VERSION)" > "$(dir $(ELASTICSEARCH_PLUGIN_CONFIG))active.json.tmp"
	@chmod 600 "$(dir $(ELASTICSEARCH_PLUGIN_CONFIG))active.json.tmp"
	@mv "$(dir $(ELASTICSEARCH_PLUGIN_CONFIG))active.json.tmp" "$(dir $(ELASTICSEARCH_PLUGIN_CONFIG))active.json"
	@echo "plugin installed & activated: $(ELASTICSEARCH_PLUGIN_CONFIG)"

PLUGIN_EXE_ETCD := db-g-plugin-etcd
ifeq ($(PLUGIN_GOOS),windows)
PLUGIN_EXE_ETCD := db-g-plugin-etcd.exe
endif
ETCD_PLUGIN_CONFIG ?= $(if $(XDG_CONFIG_HOME),$(XDG_CONFIG_HOME),$(HOME)/.config)/db-g.dev/plugins/io.db-g.etcd/$(ETCD_PLUGIN_VERSION)
etcd-plugin:
	@mkdir -p "$(ETCD_PLUGIN_OUT)/bin"
	cd $(ETCD_PLUGIN_DIR) && CGO_ENABLED=0 GOOS=$(PLUGIN_GOOS) GOARCH=$(PLUGIN_GOARCH) $(GO) build -trimpath -o "$(CURDIR)/$(ETCD_PLUGIN_OUT)/bin/$(PLUGIN_EXE_ETCD)" .
	cp $(ETCD_PLUGIN_DIR)/manifest.json "$(ETCD_PLUGIN_OUT)/manifest.json"
	@echo "plugin built: $(ETCD_PLUGIN_OUT)"

etcd-plugin-package: etcd-plugin
	CGO_ENABLED=0 $(GO) run ./tools/pluginpack \
		-in "$(ETCD_PLUGIN_OUT)" \
		-out "dist/plugins/etcd-$(ETCD_PLUGIN_VERSION)-$(PLUGIN_GOOS)-$(PLUGIN_GOARCH).dbgp" \
		-target "$(PLUGIN_GOOS)/$(PLUGIN_GOARCH)"
	@echo "plugin package: dist/plugins/etcd-$(ETCD_PLUGIN_VERSION)-$(PLUGIN_GOOS)-$(PLUGIN_GOARCH).dbgp"

etcd-plugin-install: etcd-plugin
	@mkdir -p "$(ETCD_PLUGIN_CONFIG)"
	cp -R "$(ETCD_PLUGIN_OUT)/." "$(ETCD_PLUGIN_CONFIG)/"
	@printf '{"version":"%s"}' "$(ETCD_PLUGIN_VERSION)" > "$(dir $(ETCD_PLUGIN_CONFIG))active.json.tmp"
	@chmod 600 "$(dir $(ETCD_PLUGIN_CONFIG))active.json.tmp"
	@mv "$(dir $(ETCD_PLUGIN_CONFIG))active.json.tmp" "$(dir $(ETCD_PLUGIN_CONFIG))active.json"
	@echo "plugin installed & activated: $(ETCD_PLUGIN_CONFIG)"

SQLSERVER_PLUGIN_DIR := plugins/sqlserver
SQLSERVER_PLUGIN_VERSION ?= 1.2.0
SQLSERVER_PLUGIN_OUT ?= dist/plugins/sqlserver/$(SQLSERVER_PLUGIN_VERSION)
SQLSERVER_PLUGIN_CONFIG ?= $(if $(XDG_CONFIG_HOME),$(XDG_CONFIG_HOME),$(HOME)/.config)/db-g.dev/plugins/io.db-g.sqlserver/$(SQLSERVER_PLUGIN_VERSION)
PLUGIN_EXE_SQLSERVER := db-g-plugin-sqlserver
ifeq ($(PLUGIN_GOOS),windows)
PLUGIN_EXE_SQLSERVER := db-g-plugin-sqlserver.exe
endif

sqlserver-plugin:
	@mkdir -p "$(SQLSERVER_PLUGIN_OUT)/bin"
	cd $(SQLSERVER_PLUGIN_DIR) && CGO_ENABLED=0 GOOS=$(PLUGIN_GOOS) GOARCH=$(PLUGIN_GOARCH) $(GO) build -trimpath -o "$(CURDIR)/$(SQLSERVER_PLUGIN_OUT)/bin/$(PLUGIN_EXE_SQLSERVER)" .
	cp $(SQLSERVER_PLUGIN_DIR)/manifest.json "$(SQLSERVER_PLUGIN_OUT)/manifest.json"
	@echo "plugin built: $(SQLSERVER_PLUGIN_OUT)"

sqlserver-plugin-package: sqlserver-plugin
	CGO_ENABLED=0 $(GO) run ./tools/pluginpack \
		-in "$(SQLSERVER_PLUGIN_OUT)" \
		-out "dist/plugins/sqlserver-$(SQLSERVER_PLUGIN_VERSION)-$(PLUGIN_GOOS)-$(PLUGIN_GOARCH).dbgp" \
		-target "$(PLUGIN_GOOS)/$(PLUGIN_GOARCH)"
	@echo "plugin package: dist/plugins/sqlserver-$(SQLSERVER_PLUGIN_VERSION)-$(PLUGIN_GOOS)-$(PLUGIN_GOARCH).dbgp"

sqlserver-plugin-install: sqlserver-plugin
	@mkdir -p "$(SQLSERVER_PLUGIN_CONFIG)"
	cp -R "$(SQLSERVER_PLUGIN_OUT)/." "$(SQLSERVER_PLUGIN_CONFIG)/"
	@printf '{"version":"%s"}' "$(SQLSERVER_PLUGIN_VERSION)" > "$(dir $(SQLSERVER_PLUGIN_CONFIG))active.json.tmp"
	@chmod 600 "$(dir $(SQLSERVER_PLUGIN_CONFIG))active.json.tmp"
	@mv "$(dir $(SQLSERVER_PLUGIN_CONFIG))active.json.tmp" "$(dir $(SQLSERVER_PLUGIN_CONFIG))active.json"
	@echo "plugin installed & activated: $(SQLSERVER_PLUGIN_CONFIG)"
ORACLE_PLUGIN_DIR := plugins/oracle
ORACLE_PLUGIN_VERSION ?= 1.2.0
ORACLE_PLUGIN_OUT ?= dist/plugins/oracle/$(ORACLE_PLUGIN_VERSION)
ORACLE_PLUGIN_CONFIG ?= $(if $(XDG_CONFIG_HOME),$(XDG_CONFIG_HOME),$(HOME)/.config)/db-g.dev/plugins/io.db-g.oracle/$(ORACLE_PLUGIN_VERSION)
PLUGIN_EXE_ORACLE := db-g-plugin-oracle
ifeq ($(PLUGIN_GOOS),windows)
PLUGIN_EXE_ORACLE := db-g-plugin-oracle.exe
endif

oracle-plugin:
	@mkdir -p "$(ORACLE_PLUGIN_OUT)/bin"
	cd $(ORACLE_PLUGIN_DIR) && CGO_ENABLED=0 GOOS=$(PLUGIN_GOOS) GOARCH=$(PLUGIN_GOARCH) $(GO) build -trimpath -o "$(CURDIR)/$(ORACLE_PLUGIN_OUT)/bin/$(PLUGIN_EXE_ORACLE)" .
	cp $(ORACLE_PLUGIN_DIR)/manifest.json "$(ORACLE_PLUGIN_OUT)/manifest.json"
	@echo "plugin built: $(ORACLE_PLUGIN_OUT)"

oracle-plugin-package: oracle-plugin
	CGO_ENABLED=0 $(GO) run ./tools/pluginpack \
		-in "$(ORACLE_PLUGIN_OUT)" \
		-out "dist/plugins/oracle-$(ORACLE_PLUGIN_VERSION)-$(PLUGIN_GOOS)-$(PLUGIN_GOARCH).dbgp" \
		-target "$(PLUGIN_GOOS)/$(PLUGIN_GOARCH)"
	@echo "plugin package: dist/plugins/oracle-$(ORACLE_PLUGIN_VERSION)-$(PLUGIN_GOOS)-$(PLUGIN_GOARCH).dbgp"

oracle-plugin-install: oracle-plugin
	@mkdir -p "$(ORACLE_PLUGIN_CONFIG)"
	cp -R "$(ORACLE_PLUGIN_OUT)/." "$(ORACLE_PLUGIN_CONFIG)/"
	@printf '{"version":"%s"}' "$(ORACLE_PLUGIN_VERSION)" > "$(dir $(ORACLE_PLUGIN_CONFIG))active.json.tmp"
	@chmod 600 "$(dir $(ORACLE_PLUGIN_CONFIG))active.json.tmp"
	@mv "$(dir $(ORACLE_PLUGIN_CONFIG))active.json.tmp" "$(dir $(ORACLE_PLUGIN_CONFIG))active.json"
	@echo "plugin installed & activated: $(ORACLE_PLUGIN_CONFIG)"

# Linux Local Release
lo:
	@mkdir -p "$(CONFIG_DIR)/bin"
	CGO_ENABLED=0 GOOS=linux GOARCH=amd64 $(GO) build $(RELEASE_FLAGS) -ldflags "$(RELEASE_LDFLAGS)" -o "$(CONFIG_DIR)/bin/db-g" .
	@ver="$(VERSION)"; ver="$${ver#v}"; base="$${ver%%-*}"; \
	build=$$(printf '%s\n' "$$base" | awk -F. 'NF==3 && $$1 ~ /^[0-9]+$$/ && $$2 ~ /^[0-9]+$$/ && $$3 ~ /^[0-9]+$$/ && $$2 <= 99 && $$3 <= 99 { printf "%d", $$1*10000+$$2*100+$$3; next } { printf "0" }'); \
	printf '[db-g]\nbuild=%s\nversion=%s\n' "$$build" "$$ver" > "$(CONFIG_DIR)/version.tmp"; \
	chmod 0644 "$(CONFIG_DIR)/version.tmp"; \
	mv "$(CONFIG_DIR)/version.tmp" "$(CONFIG_DIR)/version"
	@printf 'installed %s -> %s\n' "$(VERSION)" "$(CONFIG_DIR)"

install:
	$(GO) install -ldflags "$(DEV_LDFLAGS)"

# 所有测试入口都禁用结果缓存（-count=1）：否则本地/CI 会直接复用上一次的成功结果，
# 改了非 Go 输入（locale JSON、资源文件）也可能不重新执行。
TEST_TIMEOUT ?= 5m
TEST_FLAGS := -count=1 -timeout=$(TEST_TIMEOUT)

# 全量功能测试：跳过性能基准（*Perf、FrameBudget），它们由 make perf / make perf-ui 单独跑。
# 不限制 -p：性能基准已排除，各包测试各自用临时目录/独立进程环境，包间并行不会互相干扰；
# 只有基准需要独占 CPU（make perf 里仍是 -p 1）。
PERF_SKIP := Perf$$|FrameBudget$$
test:
	CGO_ENABLED=0 $(GO) test $(TEST_FLAGS) -skip '$(PERF_SKIP)' ./...
	@set -e; for dir in $(PLUGIN_DIRS); do \
		echo "test $$dir"; \
		(cd $$dir && CGO_ENABLED=0 $(GO) test $(TEST_FLAGS) -skip '$(PERF_SKIP)' ./...); \
	done

# CI 用的短测试：跳过慢/环境相关的用例，并顺便产出覆盖率、校验下限。
# 覆盖率基线只许上调：新代码若把总覆盖率拉低，这里失败，而不是悄悄退化。
COVERAGE_MIN ?= 59.5
COVERAGE_PROFILE ?= coverage.out
COVERAGE_PLUGIN_PROFILE ?= coverage-plugins.out
test-short:
	CGO_ENABLED=0 $(GO) test $(TEST_FLAGS) -short -coverprofile=$(COVERAGE_PROFILE) ./...
	@set -e; rm -f "$(COVERAGE_PLUGIN_PROFILE)"; \
	for dir in $(PLUGIN_DIRS); do \
		out=$$(mktemp); \
		(cd $$dir && CGO_ENABLED=0 $(GO) test $(TEST_FLAGS) -short -coverprofile=$$out ./...); \
		if [ -s "$(COVERAGE_PLUGIN_PROFILE)" ]; then tail -n +2 "$$out" >> "$(COVERAGE_PLUGIN_PROFILE)"; else cp "$$out" "$(COVERAGE_PLUGIN_PROFILE)"; fi; \
		rm -f "$$out"; \
	done
	@total=$$(awk 'FNR>1 {n+=$$2; if ($$3+0 > 0) c+=$$2} END {if (n>0) printf "%.1f", 100*c/n}' $(COVERAGE_PROFILE) $(COVERAGE_PLUGIN_PROFILE)); \
	if [ -z "$$total" ]; then echo "coverage: cannot compute total from $(COVERAGE_PROFILE), $(COVERAGE_PLUGIN_PROFILE)"; exit 1; fi; \
	awk -v got="$$total" -v min="$(COVERAGE_MIN)" 'BEGIN { if (got+0 < min+0) { printf "coverage check failed: %.1f%% < %.1f%% (baseline only moves up)\n", got, min; exit 1 } printf "coverage: %.1f%% (min %.1f%%)\n", got, min }'

# 英文目录的界面用例默认被 TestMain 跳过；这里用英文 locale 单独跑一遍，
# 防止 en.json 的文案在真实界面里腐烂。
test-en:
	CGO_ENABLED=0 MYGO_LOCALE=en $(GO) test $(TEST_FLAGS) ./ui \
		-run 'TestI18nEnglish|TestLanguageSectionRendersEnglish'

# 发布目标包含 Windows 与 macOS；平台相关文件只靠 linux 构建不会被编译到。
CROSS_TARGETS := windows/amd64 darwin/amd64 darwin/arm64
cross-check:
	@set -e; tmp=$$(mktemp -d); trap 'rm -rf "$$tmp"' EXIT; \
	for target in $(CROSS_TARGETS); do \
		os=$${target%/*}; arch=$${target#*/}; \
		echo "cross build $$os/$$arch"; \
		CGO_ENABLED=0 GOOS=$$os GOARCH=$$arch $(GO) build ./...; \
		for dir in $(PLUGIN_DIRS); do (cd $$dir && CGO_ENABLED=0 GOOS=$$os GOARCH=$$arch $(GO) build -o "$$tmp" ./...); done; \
	done

# 静态检查：staticcheck 由 go.mod 的 tool 指令提供，版本随仓库锁定。
# 插件是独立 module，用宿主构建出的 staticcheck 二进制在插件目录里跑。
staticcheck:
	CGO_ENABLED=0 $(GO) tool staticcheck ./...
	@tmp=$$(mktemp -d); trap 'rm -rf "$$tmp"' EXIT; \
	CGO_ENABLED=0 $(GO) build -o "$$tmp/staticcheck" honnef.co/go/tools/cmd/staticcheck; \
	for dir in $(PLUGIN_DIRS); do (cd $$dir && CGO_ENABLED=0 "$$tmp/staticcheck" ./...) || exit 1; done

# 模块健康：go.mod/go.sum 必须与源码一致，依赖缓存校验通过；宿主与插件各自独立。
# 插件用本地 replace 引用宿主，go mod verify 无法校验本地替换目录，只做 tidy 一致性检查。
mod-check:
	$(GO) mod verify
	$(GO) mod tidy -diff
	@set -e; for dir in $(PLUGIN_DIRS); do (cd $$dir && $(GO) mod tidy -diff); done

# fuzz 冒烟：每个目标单独跑（go test 一次只支持一个 -fuzz），种子语料在普通 go test 里也会执行。
FUZZ_TIME ?= 15s
fuzz:
	CGO_ENABLED=0 $(GO) test ./app -run '^$$' -fuzz 'FuzzSplitStatements' -fuzztime=$(FUZZ_TIME)
	CGO_ENABLED=0 $(GO) test ./sql -run '^$$' -fuzz 'FuzzStatementScope' -fuzztime=$(FUZZ_TIME)

# 真实数据源集成：默认跳过；设置 DBG_REQUIRE_INTEGRATION=1 时缺环境直接失败。
# 用 INTEGRATION_PKGS 可只跑部分驱动（例如本地只起 PG/MySQL：INTEGRATION_PKGS='./driver/postgres ./driver/mysql ./mcp'）。
INTEGRATION_PKGS ?= ./driver/... ./mcp
integration:
	CGO_ENABLED=0 DBG_REQUIRE_INTEGRATION=1 $(GO) test $(TEST_FLAGS) $(INTEGRATION_PKGS)
integration-duckdb:
	cd $(DUCKDB_PLUGIN_DIR) && CGO_ENABLED=0 DBG_REQUIRE_INTEGRATION=1 $(GO) test $(TEST_FLAGS) .
integration-elasticsearch:
	cd $(ELASTICSEARCH_PLUGIN_DIR) && CGO_ENABLED=0 DBG_REQUIRE_INTEGRATION=1 $(GO) test $(TEST_FLAGS) -run '^TestElasticsearchIntegration$$' .
integration-etcd:
	cd $(ETCD_PLUGIN_DIR) && CGO_ENABLED=0 DBG_REQUIRE_INTEGRATION=1 $(GO) test $(TEST_FLAGS) -run '^TestEtcdIntegration$$' .
integration-sqlserver:
	cd $(SQLSERVER_PLUGIN_DIR) && CGO_ENABLED=0 DBG_REQUIRE_INTEGRATION=1 $(GO) test $(TEST_FLAGS) -run '^TestSQLServerIntegration$$' .
integration-oracle:
	cd $(ORACLE_PLUGIN_DIR) && CGO_ENABLED=0 DBG_REQUIRE_INTEGRATION=1 $(GO) test $(TEST_FLAGS) -run '^TestOracleIntegration$$' .

# 并发检查：覆盖所有包；CI 的 race job 单独用 CGO_ENABLED=1 跑。
RACE_PKGS ?= ./...
RACE_TIMEOUT ?= 10m
race-check:
	CGO_ENABLED=1 $(GO) test -race -count=1 -short -timeout=$(RACE_TIMEOUT) $(RACE_PKGS)
	@set -e; for dir in $(PLUGIN_DIRS); do (cd $$dir && CGO_ENABLED=1 $(GO) test -race -count=1 -short -timeout=$(RACE_TIMEOUT) ./...); done

vet:
	CGO_ENABLED=0 $(GO) vet ./...
	$(GO) tool mygo vet .
	@set -e; for dir in $(PLUGIN_DIRS); do (cd $$dir && CGO_ENABLED=0 $(GO) vet ./...); done

# 国际化：status 列出全部中文字面量，check 只报 ui/app 的未翻译项（CI 用）
i18n-status:
	CGO_ENABLED=0 $(GO) run ./tools/l10nscan -all

i18n-check:
	CGO_ENABLED=0 $(GO) run ./tools/l10nscan
	$(GO) tool mygo i18n check

gofmt-check:
	@unformatted="$$(gofmt -l .)"; \
	if [ -n "$$unformatted" ]; then \
		echo "gofmt found unformatted files:"; echo "$$unformatted"; exit 1; \
	fi

# 生成物漂移检查：mygo 生成的 locale catalog 必须与源一致。
gen-check:
	$(GO) tool mygo generate
	@git diff --exit-code -- locales/catalog_gen.go || { \
		echo "locales/catalog_gen.go is stale; run: make gen-check"; exit 1; }

# 图标需要本机 lucide-react 缓存，不在 CI 跑；改了 icons 表后手动执行。
icons:
	node tools/lucideicons/main.mjs

# 本地与 CI 共用的验证入口（CI 传 GO=go）。
ci: gofmt-check gen-check mod-check vet staticcheck i18n-check test-short test-en cross-check

# 无头性能体检：绑定 4 个逻辑 CPU 跑 PERF_ROUNDS 轮，报告写 <AppConfigDir>/perf/。
# 每轮的分位数取中位数后合并，约 3 分钟；perf 目标仅支持 Linux（需要 taskset）。
# 不用单核：大 SQL 的 op 场景有 GC 并行，单核会把 GC 串行化并放大波动。
PERF_CPUS ?= $(shell n=$$(nproc 2>/dev/null || echo 1); [ "$$n" -ge 4 ] && echo 0-3 || echo 0-$$((n-1)))
PERF_GOMAXPROCS ?= 4
PERF_ROUNDS ?= 3
PERF_UI_DURATION ?= 15s
perf:
	@command -v taskset >/dev/null 2>&1 || { echo "perf 需要 taskset（Linux）"; exit 1; }
	CGO_ENABLED=0 DBG_PERF=1 GOMAXPROCS=$(PERF_GOMAXPROCS) taskset -c $(PERF_CPUS) $(GO) test ./ui -run 'Perf|FrameBudget' -p 1 -count $(PERF_ROUNDS) -v

# 并排对比两份报告：make perf-diff A=旧.json B=新.json [ARGS=-c,-d]
# ARGS 里用逗号分隔多个开关；-d 时 A/B 只写文件名，到 <配置目录>/perf 与 perf-ui 下查找。
perf-diff:
	CGO_ENABLED=0 $(GO) run ./tools/perfcompare "$(A)" "$(B)" $(ARGS)

# 真实窗口渲染压测：开窗口连续重建 1280x800 的编辑器+10 万行结果网格。
# 结果写 <AppConfigDir>/perf-ui/，临时配置写 perf-ui/tmp/<runID>/；需要图形环境。
perf-ui:
	@command -v taskset >/dev/null 2>&1 || { echo "perf-ui 需要 taskset（Linux）"; exit 1; }
	@test -n "$$DISPLAY$$WAYLAND_DISPLAY" || { echo "perf-ui 需要 DISPLAY 或 WAYLAND_DISPLAY"; exit 1; }
	CGO_ENABLED=0 GOMAXPROCS=$(PERF_GOMAXPROCS) taskset -c $(PERF_CPUS) $(GO) run . -perf-ui -perf-duration $(PERF_UI_DURATION)
