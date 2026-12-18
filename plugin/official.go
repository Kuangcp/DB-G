package plugin

import "crypto/ed25519"

// OfficialCatalogURL 是随 DB-G Release 发布的官方插件目录。
// 目录和目录签名分别是 plugin-catalog.json 与 plugin-catalog.json.sig。
// 使用 latest/download 让旧版本也能看到当前发布目录；不兼容的新插件版本由
// engines.db-g 在 Refresh 时过滤。
const OfficialCatalogURL = "https://github.com/Kuangcp/DB-G/releases/latest/download/plugin-catalog.json"

// OfficialPublicKey 是官方插件目录/包签名公钥（base64 Ed25519 公钥）。
// 与 mygo.json 的更新公钥相同：插件和本体更新都由同一个发布私钥签名，
// 私钥只存在于 GitHub Actions secret 和发布者的密钥库中。
const OfficialPublicKey = "e/kNn8TQumYowQufTGGqOVL6f2wKVJPGjHRyMV50LiQ="

// OfficialTrustedKeys 返回官方内置受信公钥；解析失败时返回空切片（只会出现在
// 源码被破坏的构建里）。
func OfficialTrustedKeys() []ed25519.PublicKey {
	keys, err := ParseTrustedKeys(OfficialPublicKey)
	if err != nil {
		return nil
	}
	return keys
}
