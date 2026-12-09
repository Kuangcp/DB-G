# Vendored Lobe UI theme

`theme.go`, `tokens.go` and `tokens_gen.go` are copied from
[`lobehub/lobe-mygo`](https://github.com/lobehub/lobe-mygo) `pkg/theme`
(MIT, see `LICENSE`) at commit `5b3ecde`, because the module has no published
tag yet and Go proxies cannot resolve that pseudo-version.

`tokens_gen.go` is generated there from `@lobehub/ui`; do not hand-edit the
token values. To update, copy `theme.go`, `tokens.go` and `tokens_gen.go` from
the lobe-mygo checkout and keep the package name `theme` (db-g imports it as
`lobe "db-g/ui/lobe"`), then adapt two things:

- **Types.** db-g's mygo `v1.0.0-beta.9` only exposes colors on
  `github.com/egoist/mygo/style`, while upstream (mygo `v0.10.0`) uses the same
  names (`Color`, `RGB`, `RGBA`, `Transparent`, `Hex`) on
  `github.com/egoist/mygo/ui`. Import `s "github.com/egoist/mygo/style"` and
  rewrite those references in `theme.go` and `tokens_gen.go` to `s.*`; keep
  `ui` for `ui.Theme`.
- **Mapping.** The token→`ui.Theme` mapping in `theme.go` is db-g's, not
  upstream's: `Surface`/`SurfaceHover`/`SurfacePressed` (Lobe
  `BgContainer`/`FillTertiary`/`FillSecondary`), `Border` (`t.Border`),
  `Selection` (`Primary.Alpha(0.25)`) and `Focus` (`Info.Alpha(0.55)`) all
  differ from upstream. Keep these values and only take upstream's token
  changes.

Upstream `pkg/theme` also has `apply.go` (`Config`), `shadow.go` (`Elevate`) and
`size.go` (`Size`); db-g does not use them and does not vendor them.
