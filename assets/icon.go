// Package assets 存放随程序打包的静态资源。
package assets

import _ "embed"

// IconPNG 是应用图标（256×256 PNG），窗口图标、安装器与界面内展示共用。
//
//go:embed icon-256.png
var IconPNG []byte
