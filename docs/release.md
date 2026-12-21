# 发布与自动更新

发布由 `Kuangcp/DB-G` 的 GitHub Releases 承担，也是应用内置 mygo Updater 的更新源。
本文维护版本规则、签名密钥、打标签与发布步骤；构建配置在仓库根的 `mygo.json`。

## 版本号

- 正式版标签为 `v<major>.<minor>.<patch>`（例如 `v1.0.1`）或四段的
  `v<major>.<minor>.<patch>.<patch>`（例如 `v1.0.9.1`）；应用版本取自标签，`mygo.json` 的
  `version` 只用于本地构建，CI 会在检出副本里改写，不提交版本号改动。
- 预发布标签在版本号后加 `-<pre>`，例如 `v1.1.0-beta`。Release workflow 会把它发布为
  GitHub prerelease 且**不设为 latest**：稳定用户的自动更新、`install.sh` 默认下载与
  `latest/download/plugin-catalog.json` 都继续指向稳定版；预发布资产需要从对应标签页手动下载。
- **段数决定是否构建 macOS**：四段标签才构建 `darwin/universal`（`.app` / DMG / 更新归档）并
  发布 macOS 资产；三段标签只构建 Linux 与 Windows，macOS 用户停留在上一个带 macOS 包的版本。
  预发布后缀不改变段数（`v1.1.0-beta` 按三段处理）。GitHub 托管的 arm64 macOS runner 经常无容量，
  任务排队 15 分钟后被取消，所以 macOS 腿改为在 `macos-26-intel` 上交叉编译两个 slice。
- 每个标签必须在 `CHANGELOG.md` 有 `## <version>` 小节；该小节会进入更新清单，显示在应用的更新窗口。
- 标签必须与 `CHANGELOG.md` 对应；`Release` workflow 校验失败时不会创建构建产物。

## 签名密钥

更新归档用 Ed25519 私钥签名，公钥已写入 `mygo.json` 的 `updates.publicKey`，随安装包分发。
已安装应用只接受同一私钥签名的更新。

mygo 1.0.0-beta.13 起更新清单还会写入 `signature2`（签名归档的平台/版本/应用标识），
新版应用必须校验它；私钥和 `updates.publicKey` 不变，旧版应用仍校验兼容的 `signature`。
如果以后启用 ML-DSA / SLH-DSA，再在 `mygo.json` 的 `updates.publicKeys` 增加公钥并配置对应的
`MYGO_UPDATER_PRIVATE_KEY_<ALGORITHM>` secret。

密钥位置（本机，权限 0600，**绝不提交**）：

```
~/.config/db-g/update-keys/mygo-update.key   # 私钥，放入 GitHub secret
~/.config/db-g/update-keys/mygo-update.pub   # 公钥，已写入 mygo.json
```

首次配置或换机时，把私钥加入仓库 secret：

```sh
gh secret set MYGO_UPDATER_PRIVATE_KEY < ~/.config/db-g/update-keys/mygo-update.key
```

丢失私钥会使已安装应用无法再收到更新；泄露则可向用户推送任意代码。私钥同时保存在密码管理器里。
重新生成密钥会让旧安装无法更新，只能让用户手动重装。

## 插件目录与签名

官方插件目录是 GitHub Release 资产 `plugin-catalog.json`，旁边是 `plugin-catalog.json.sig`；
应用默认从 `https://github.com/Kuangcp/DB-G/releases/latest/download/plugin-catalog.json`
读取，并用内置的 `plugin/official.go:OfficialPublicKey` 校验目录签名。目录里的每个
`.dbgp` 还带一个对 SHA-256 的签名，宿主安装前再次校验。

插件的签名和本体更新共用 `MYGO_UPDATER_PRIVATE_KEY` / `mygo.json:updates.publicKey`，
因此已安装 DB-G 的用户无需额外分发插件公钥。私钥轮换会同时影响本体更新与插件校验；
如果以后要拆成独立密钥，改 `plugin/official.go` 的常量并在发布流程里使用独立 secret。

Release workflow 的 `plugins` job 会为 `plugins/*` 下的全部官方插件（DuckDB、Elasticsearch/OpenSearch、
etcd、SQL Server、Oracle）在 `linux/amd64`、`windows/amd64`、`darwin/amd64`、`darwin/arm64`
四个平台各打一个 `.dbgp`，DuckDB 还会从官方 Release 下载并打包对应平台的共享库；`plugin-catalog` job
汇总所有插件包，用发布私钥签 artifact 与目录。插件是纯 Go（DuckDB 运行时加载共享库），四个平台都在
`ubuntu-latest` 交叉编译，所以三段标签即使不构建 macOS 本体，插件目录仍包含两个 darwin 包。
官方目录和插件包必须一起上传到同一个 Release。

预发布 Release 也会带签名插件目录，但应用默认读取 `latest/download/plugin-catalog.json`，
看到的仍是稳定版目录；要测试某个预发布的插件，在插件中心把目录 URL 改成该标签的
`https://github.com/Kuangcp/DB-G/releases/download/<tag>/plugin-catalog.json`。

手动生成（本地）：

```sh
go run ./tools/plugincatalog \
  -plugins plugins \
  -artifacts dist/plugins \
  -targets linux/amd64,windows/amd64,darwin/amd64,darwin/arm64 \
  -tag v1.1.0 \
  -out dist/plugins/official/plugin-catalog.json \
  -key "$MYGO_UPDATER_PRIVATE_KEY"
```

工具扫描 `plugins/*/manifest.json`，按 `<目录名>-<插件版本>-<os>-<arch>.dbgp` 匹配
`dist/plugins` 里的包，并检查每个插件都具备 `-targets` 指定的全部平台。

目录签名格式是 base64 Ed25519(目录原始 JSON 字节)；插件包签名是
base64 Ed25519(包的 SHA-256)。签名工具也提供 `tools/pluginsign -digest` 用于单独签名
已有的 `.dbgp`。

## 本地构建与验证

开发构建（不签名更新、不写入正式数据目录）：

```sh
make run
```

带签名更新的本地构建（产物在 `dist/`）：

```sh
MYGO_UPDATER_PRIVATE_KEY="$(cat ~/.config/db-g/update-keys/mygo-update.key)" \
  CGO_ENABLED=0 MYGO_LDFLAGS="-X db-g/app.buildVersion=1.0.1 -X db-g/app.releaseBuild=1 -X db-g/app.updateBuild=1" \
  go tool mygo build -platform linux/amd64
```

`mygo build` 会生成安装包、更新归档 `db-g-<version>-<target>.tar.gz` 与
`update-<target>.json`。没有私钥时仍会构建应用，但不生成更新文件；发布 CI 要求更新文件存在。

## 发布步骤

1. 在 `CHANGELOG.md` 写好目标版本的小节，确认目标提交已包含要发布的内容。
2. 打标签并推送到 GitHub 仓库（本仓库 GitHub remote 为 `hub`）：

   ```sh
   git tag v1.1.0-beta
   git push hub v1.1.0-beta
   ```

3. `.github/workflows/release.yml` 自动执行：
   - **draft-release**：校验标签、CHANGELOG 与 `mygo.json` 更新配置，按标签段数生成构建矩阵
     （四段含 macOS），创建草稿 Release；带 `-` 后缀的标签同时标记为 prerelease 且不设为 latest。
   - **build**：`linux/amd64`、`windows/amd64` 在 `ubuntu-latest` 上、`darwin/universal` 在
     `macos-26-intel` 上并行；均写入版本/构建标记，`go tool mygo build` 构建并用 secret 签名更新。
     macOS 的 `.app` 签名、DMG 生成需要 `codesign` / `hdiutil`，只能在该平台上跑。Linux 腿还会在
     官方 `archlinux:base-devel` 容器里用 mygo 生成的 `PKGBUILD` 运行 `makepkg`，产出
     `db-g-<版本>-1-x86_64.pkg.tar.zst`，并在容器内用 `pacman -U` 真实安装一次做校验。
   - **plugins / plugin-catalog**：四个平台交叉构建 `plugins/*` 下的全部插件，汇总并签名目录。
   - **publish**：核对安装包、更新归档、清单与安装脚本齐全后发布 Release；稳定版设为 latest，
     预发布保持 prerelease 且不设为 latest。
4. 失败时可在 Actions 里 “Re-run failed jobs”；发布前先看草稿资产。标签或 CHANGELOG 有误时，
   修正后删除并重打标签。

## 产物与更新行为

| 文件 | 说明 |
|---|---|
| `db-g-<version>-linux-amd64.tar.gz` | Linux 安装归档（含 `install.sh`），也是更新归档 |
| `db-g_<version>_amd64.deb` | Debian/Ubuntu 包；系统包管理器安装的版本不参与自更新 |
| `db-g-<version>-1-x86_64.pkg.tar.zst` | Arch Linux 包；`pacman -U` 或双击（包管理器接管）即可安装，系统包管理器安装的版本不参与自更新 |
| `db-g-setup-<version>-amd64.exe` | Windows 每用户安装包 |
| `db-g-<version>-windows-amd64.tar.gz` | Windows 更新归档 |
| `db-g-<version>.dmg` | macOS 通用安装镜像（Apple silicon + Intel，`DB-G.app` 拖入「应用程序」） |
| `db-g-<version>-darwin-universal.tar.gz` | macOS 更新归档，内含签名后的 `DB-G.app` |
| `update-linux-amd64.json` / `update-windows-amd64.json` / `update-darwin-universal.json` | 签名更新清单，应用从这里检查新版本 |
| `install.sh` / `install-macos.sh` / `install.ps1` / `SHA256SUMS` / `PKGBUILD` | 安装与校验辅助文件 |

预发布的 Debian 包用 `~` 表示预发布顺序，例如 `db-g_1.1.0~beta_amd64.deb`；GitHub Release
会把资产名里的 `~` 改写成 `.`（`db-g_1.1.0.beta_amd64.deb`），workflow 在核对时做同样归一化。

Arch 包的 `pkgver` 不能含连字符，mygo 会把预发布后缀并进版本号（`1.1.0-beta` →
`db-g-1.1.0beta-1-x86_64.pkg.tar.zst`），并把构建期依赖交给 `makepkg --nodeps` 跳过；
包内只有已构建的文件，`depends` 仍来自 `PKGBUILD`（GTK 4.14 或更新）。

macOS 资产（`.dmg`、`darwin-universal` 归档、`update-darwin-universal.json`、`install-macos.sh`）
只在四段标签的发布里存在；三段标签的发布没有它们，`publish` 的资产核对也会按矩阵跳过。

macOS 只有一个通用包，不按架构分两份：Intel 与 Apple silicon 装同一个 `.app`。构建时 `mygo build`
在 Linux 上只能生成未签名（ad-hoc）的 bundle 且不生成 DMG，所以该目标在 `macos-26-intel` 上跑；
CI 校验 `codesign --verify --deep --strict`、`lipo -archs` 含 `x86_64` 与 `arm64`、
`CFBundleIdentifier` 等于 `com.kuangcp.dbg`。macOS 目录下 mygo 也会生成一份 `install.sh`，
与 Linux 的重名，CI 会把它改名成 `install-macos.sh` 并替换脚本内自引用后一并发布。

没有 Developer ID 时 macOS 包是 ad-hoc 签名：从浏览器下载的 DMG 会被 Gatekeeper 拦住，
推荐用 `curl -fsSL https://github.com/Kuangcp/DB-G/releases/latest/download/install-macos.sh | sh`
安装（curl 不写 quarantine 标记），或右键「打开」。配置 Developer ID 与公证凭据后（见下节），
DMG 可直接拖入「应用程序」。

Linux 的 `install.sh` 由 `packaging/install.sh` 在 CI 里替换 mygo 默认脚本后生成：安装到当前用户
`~/.config/db-g/bin/db-g`（`XDG_CONFIG_HOME` 优先），desktop 写 `~/.local/share/applications/db-g.desktop`，
图标写 `~/.local/share/icons/db-g.png`，版本写 `~/.config/db-g/version`；`--uninstall` 只删这些
安装文件，保留连接库与控制台。CI 会用本地归档在临时 HOME 里跑一次安装/卸载校验。

应用启动后由 `plugins/updater/native` 在后台检查新版本；发现更新时显示原生更新窗口，
确认后下载、校验签名、替换文件并在下次启动进入新版本。开发构建与包管理器安装的版本会明确报告
更新不可用。

## 签名与平台提示

- 更新归档的签名由 `MYGO_UPDATER_PRIVATE_KEY` 完成，是自动更新的安全边界。
- 当前没有配置 Windows 代码签名证书或 macOS Developer ID；Windows SmartScreen 可能提示
  “未知发布者”，macOS 的 `.app` 是 ad-hoc 签名（Gatekeeper 对浏览器下载的 DMG 会拦一次），
  Linux 无此限制。
- 接 macOS Developer ID：`base64 -i cert.p12 | gh secret set MACOS_CERTIFICATE`、
  `MACOS_CERTIFICATE_PASSWORD`、`APPLE_ID`、`APPLE_TEAM_ID`、`APPLE_APP_PASSWORD`，在 macOS
  job 里导入到临时 keychain 并 `xcrun notarytool store-credentials`，再给 `mygo.json` 的
  `macos` 加 `signingIdentity` 与 `notarize.keychainProfile`；不做公证时 CI 的
  `codesign --verify` 仍会验 ad-hoc 签名，能查出 bundle 被改坏。
- Windows 同理接入 `WINDOWS_CERTIFICATE` / `WINDOWS_CERTIFICATE_PASSWORD`（`osslsigncode`）；
  两者都不改变更新签名的密钥。
