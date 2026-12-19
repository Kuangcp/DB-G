package ui

import (
	"errors"
	"strconv"
	"strings"

	"github.com/egoist/mygo"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"db-g/app"
	"db-g/engine"
	"db-g/locales"
)

func (a *root) connModal() {
	c := ui.Current()
	// 删除确认弹窗的开关必须先订阅再分支：只在打开时才读普通 bool，
	// 右键菜单改状态不会让侧栏重建，弹窗要等下一次无关点击才出现。
	deleteOpen := a.dialogFlag(&a.connForm.DeleteOpen)
	if deleteOpen.Peek() {
		a.deleteModal()
		return
	}
	// DialogBase 而不是 Modal：面板内边距要从默认 20 收到 10，
	// 且点弹窗外/按 Escape 不能关掉——填了一半的表单不能白丢。
	ui.Watch(func() bool { return a.connForm.OpenSig.Get() }, func(open, _ bool) {
		if !open && a.connForm.Open {
			a.connForm.OpenSig.Set(true)
		}
	})
	ui.DialogBase(a.connForm.OpenSig, func(backdrop, panel ui.Element) {
		ui.Dynamic(func() {
			a.connForm.Ver.Get()
			a.connForm.Open = a.connForm.OpenSig.Peek()
			t := themeOf(c)
			sz := ui.Untrack(func() ui.Size { return c.Size().Get() })
			winW, winH := sz.Width, sz.Height
			backdrop.Style(s.Background(s.RGBA(0, 0, 0, 0.4)))
			panel.Style(s.Padding(t.Space(2.5)), s.Gap(t.Space(3)), s.Radius(t.Space(2.5)),
				s.Background(s.Palette.Background), s.MaxWidth(winW-t.Space(10)), s.MaxHeight(winH-t.Space(10)),
				s.Shadow(s.BoxShadow{Y: 10, Blur: 30, Color: s.RGBA(0, 0, 0, 0.3)}),
				s.Width(connFormWidth), s.Height(connFormHeight))
			radius := controlRadius()
			// 左右布局：左侧数据源列表（无按钮外观、行间分隔线、选中高亮），右侧表单。
			ui.Row().Style(s.Width(s.Fill), s.Height(s.Fill), s.Gap(0)).Children(func() {
				ui.ScrollView().Style(s.Width(168), s.Height(s.Fill)).Children(func() {
					for _, m := range connKindMetas() {
						a.connKindRow(m)
					}
				})
				ui.Box().Style(s.Width(1), s.Height(s.Fill), s.Background(s.Palette.Border))
				ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill), s.Padding(0, 6, 0, 8), s.Gap(8)).Children(func() {
					ui.Row().Style(s.Align(s.Center)).Children(func() {
						ui.Text(locales.ConnFormTitle(kindLabel(a.connForm.Kind))).Style(s.FontWeight(s.Bold))
					})
					ui.ScrollView().Style(s.Width(s.Fill), s.Grow(1), s.Gap(8)).Children(func() {
						nameInput := func() ui.Element {
							return ui.TextInput(a.connForm.Name).Placeholder(locales.ConnFormName()).
								Label(locales.ConnFormName()).Style(s.Radius(radius)).AutoFocus()
						}
						if a.store != nil && len(a.store.Folders()) > 0 {
							// 位置选择器紧挨名称、不加「位置」文字标签：内容（根目录/文件夹名）
							// 已经说明它是什么，文字只会占地方。
							ui.Row().Style(s.Gap(8), s.Align(s.Center)).Children(func() {
								a.folderSelect()
								nameInput().Style(s.Width(s.Fill), s.Height(s.Fill))
							})
						} else {
							nameInput()
						}
						meta := kindMeta(a.connForm.Kind)
						if !meta.LocalFile {
							if len(meta.Fields) > 0 {
								a.connPluginFields(radius, meta.Fields)
							} else {
								showDB := !meta.NoDatabase
								if meta.DatabaseIndex && strings.EqualFold(connProtoNameFor(a.connForm.Kind, a.connProto), "cluster") {
									showDB = false
								}
								if showDB {
									ph := locales.ConnFormDatabase()
									if meta.DatabaseIndex {
										ph = locales.ConnFormDatabaseIndex()
									}
									ui.TextInput(a.connForm.DB).Placeholder(ph).Style(s.Radius(radius))
								}
								ui.Row().Style(s.Gap(6)).Children(func() {
									ui.TextInput(a.connForm.Host).Placeholder(locales.ConnFormHost()).Style(s.Radius(radius), s.Width(s.Fill), s.Height(s.Fill))
									ui.TextInput(a.connForm.Port).Placeholder(locales.ConnFormPort()).Style(s.Radius(radius))
								})
								ui.Row().Style(s.Gap(6)).Children(func() {
									ui.TextInput(a.connForm.User).Placeholder(locales.ConnFormUser()).Style(s.Radius(radius), s.Grow(1), s.Height(s.Fill))
									a.connPasswordInput(radius)
								})
								if len(meta.Protocols) > 0 {
									// 协议决定连接方式与默认端口：ClickHouse 是 native/http/https，
									// Redis 是 standalone/cluster/sentinel。端口跟随协议默认值。
									ui.Row().Style(s.Gap(8), s.Align(s.Center)).Children(func() {
										ui.Text(locales.ConnFormProtocol()).Style(s.FontSize(12), s.TextColor(s.Palette.TextMuted))
										protoSig := ui.NewSignal(a.connProto)
										bindChange(protoSig, func(v int) {
											a.connProto = v
											a.applyConnProto()
											a.bumpConnForm()
										})
										ui.Segmented(protoSig, protocolLabels(meta.Protocols)...).Style(s.Radius(radius))
										ui.Spacer()
									})
								}
								if a.connForm.Kind == "redis" {
									ui.TextInput(a.connForm.KeySep).Placeholder(locales.ConnFormKeySep()).
										Tooltip(locales.ConnFormKeySepTip()).Style(s.Radius(radius))
								}
							}
							if len(meta.ExtraFields) > 0 {
								a.connPluginFields(radius, meta.ExtraFields)
							}
							// TLS 是通用的：MySQL/PostgreSQL/rqlite/Redis 用开关；ClickHouse 的 https
							// 协议本身就隐含 TLS，所以只保留 CA / 跳过校验。
							a.connTLSSection(radius, a.connForm.Kind != "clickhouse")
							if len(meta.Fields) == 0 {
								ui.TextInput(a.connForm.Params).Placeholder(paramsPlaceholder(a.connForm.Kind)).Style(s.Radius(radius))
							}
						} else {
							placeholder := locales.ConnFormFilePath()
							if a.connForm.Kind == "sqlite" {
								placeholder = locales.ConnFormSqlitePath()
							}
							ui.Row().Style(s.Gap(6)).Children(func() {
								ui.TextInput(a.connForm.Path).Placeholder(placeholder).Style(s.Radius(radius), s.Width(s.Fill), s.Height(s.Fill))
								ui.Button(locales.ConnFormBrowse()).Style(s.Radius(radius)).OnClick(func() {
									a.browsePath()
								})
								ui.Button(locales.ConnFormNewFile()).Style(s.Radius(radius)).OnClick(func() {
									a.newDatabaseFile()
								})
							})
							if meta.DSNOptions {
								ui.TextInput(a.connForm.Params).Placeholder(paramsPlaceholder(a.connForm.Kind)).Style(s.Radius(radius))
							}
						}
						ui.TextInput(a.connForm.Timeout).
							Placeholder(locales.ConnFormTimeout()).Style(s.Radius(radius))
						ui.Row().Style(s.Gap(6), s.Align(s.Center)).Children(func() {
							full := len(a.connForm.Tags) >= app.MaxConnTags
							// 色点+输入框自解释，不再画「标签」文字。
							swatch := ui.Button("●").Style(s.FontSize(13), s.TextColor(tagColor(themeOf(c), a.connForm.TagColor)), s.Radius(radius), s.Padding(2, 8)).Disabled(full)
							swatch.Label(locales.ConnFormTagColor(tagColorLabel(a.connForm.TagColor)))
							swatch.Tooltip(locales.ConnFormTagColor(tagColorLabel(a.connForm.TagColor)))
							swatch.OnClick(func() {
								a.connForm.TagColor = nextTagColor(a.connForm.TagColor)
								a.bumpConnForm()
							})
							placeholder := locales.ConnFormTagPlaceholder()
							if full {
								placeholder = locales.ConnFormTagsFullPlaceholder()
							}
							cb := ui.ComboboxBase(a.connForm.TagSig)
							cb.Input.Placeholder(placeholder).Style(s.Radius(radius)).Style(s.Width(s.Fill), s.Height(s.Fill)).
								Label(locales.ConnFormAddTag()).Tooltip(locales.ConnFormTagsMax()).Disabled(full)
							cb.Popup(func(panel ui.Element) {
								theme := themeOf(c)
								panel.Style(s.Padding(4)).Style(s.Radius(radius)).Style(s.Background(s.Palette.Background)).Style(s.BorderWidth(1), s.BorderColor(s.Palette.Border))
								suggestions := a.tagSuggestions()
								if len(suggestions) == 0 {
									ui.Text(locales.ConnFormNoTags()).Style(s.FontSize(11.5), s.TextColor(s.Palette.
										TextMuted), s.Padding(4, 8))
									return
								}
								for _, tag := range suggestions {
									item := cb.Item(tag.Label).Style(s.Padding(3, 8)).Style(s.Radius(radius))
									item.Style(s.Hover(s.Background(s.Palette.Accent.Alpha(0.12))))
									item.Children(func() {
										ui.Text("●").Style(s.FontSize(8), s.TextColor(tagColor(theme, tag.Color)))
										ui.Text(tag.Label).Style(s.FontSize(12), s.SingleLine(true))
										ui.Spacer()
									})
									item.OnClick(func() {
										a.addConnFormTag(tag.Label, a.tagColorByLabel(tag.Label))
										a.bumpConnForm()
									})
								}
							})
							cb.Input.OnSubmit(func() {
								if full {
									return
								}
								if a.addConnFormTag(a.connForm.TagSig.Peek(), a.connForm.TagColor) {
									a.bumpConnForm()
								}
							})
							for _, tag := range a.connForm.Tags {
								tag := tag
								editTagChip(tag, func() {
									a.removeConnFormTag(tag.label)
									a.bumpConnForm()
								})
							}
						})
						ui.Checkbox(a.connForm.Guard, locales.ConnFormBlockGuard())
						ui.Checkbox(a.connForm.AIStrict, locales.ConnFormAIStrict()).Tooltip(locales.ConnFormAIStrictTip())
						ui.Row().Style(s.Gap(8), s.Align(s.Center)).Children(func() {
							ui.Text(locales.ConnFormAIMaskColumns()).Style(s.FontSize(11.5), s.TextColor(s.Palette.TextMuted), s.Width(150))
							ui.Spacer()
							ui.TextInput(a.connForm.MaskColumns).
								Placeholder(locales.ConnFormAIMaskColumnsPlaceholder()).
								Label(locales.ConnFormAIMaskColumns()).
								Style(s.Radius(radius), s.Width(s.Fill))
						})
						ui.Text(locales.ConnFormAIMaskColumnsTip()).Style(s.FontSize(10.5), s.TextColor(s.Palette.TextMuted))
					})

					if a.connForm.Err != "" {
						ui.Text(a.connForm.Err).Style(s.TextColor(s.Palette.Danger))
					}
					if a.connForm.TestMsg != "" {
						col := s.Palette.Success
						if a.connForm.TestErr {
							col = s.Palette.Danger
						}
						ui.Text(a.connForm.TestMsg).Style(s.FontSize(12), s.TextColor(col), s.SingleLine(true)).Tooltip(a.connForm.TestMsg)
					}
					if a.connForm.URLErr != "" {
						ui.Text(a.connForm.URLErr).Style(s.FontSize(11), s.TextColor(s.Palette.Danger), s.SingleLine(true)).Tooltip(a.connForm.URLErr)
					}
					// 底栏左侧「解析URL」+「更多操作」，右侧紧挨的「测试/保存」；关闭是面板右上角的 X。
					ui.Row().Style(s.Gap(8), s.Align(s.Center)).Children(func() {
						ui.Button(locales.ConnFormURLParseClipboard()).Style(s.Radius(radius), s.Height(36)).OnClick(func() {
							a.connForm.URL = c.Clipboard().Text()
							a.applyConnURL()
						})
						// 导出/导入是低频辅助动作，收进「更多操作」下拉菜单。
						ui.MenuButton(locales.ConnFormMore(), func(menu *ui.Menu) {
							menu.Item(locales.ConnFormExport()).Tooltip(locales.ConnFormExportTip()).OnClick(func() {
								a.exportConnForm()
							})
							menu.Separator()
							menu.Item(locales.ConnFormImport()).Tooltip(locales.ConnFormImportTip()).OnClick(func() {
								a.importConnForm()
							})
						}).Style(s.FontSize(12))
						ui.Spacer()
						if a.connForm.TestBusy {
							ui.Button(locales.ConnFormCancelTest()).Style(s.Radius(radius)).OnClick(func() {
								a.cancelConnTest()
								a.bumpConnForm()
							})
						} else {
							ui.Button(locales.ConnFormTest()).Style(s.Radius(radius), s.Height(36)).OnClick(func() {
								a.testConnForm()
								a.bumpConnForm()
							})
						}
						ui.PrimaryButton(locales.CommonSave()).Style(s.Radius(radius), s.Height(36)).OnClick(func() {
							a.saveConnForm()
						})
					})
				})
			})
			// 关闭 × 脱离表单列的 flex 流，绝对定位在面板右上角（画在内容之后，盖在标题行留白上）。
			iconButtonPlain(iconClose, locales.CommonClose(), s.Palette.TextMuted).
				Style(s.Position(s.Absolute), s.Top(t.Space(2)), s.Right(t.Space(2))).OnClick(func() {
				a.connForm.Open = false
				a.connForm.OpenSig.Set(false)
			})
		})
	})
}

// connTLSSection 是默认折叠的 TLS 配置区：折叠时只占一行，展开后才显示开关与 CA。
func (a *root) connTLSSection(radius float32, showTLS bool) {
	c := ui.Current()
	t := themeOf(c)
	header := ui.ButtonBase().Label(locales.ConnFormSSLSection()).Style(s.Gap(6), s.Align(s.Center), s.Padding(t.Space(0.75), t.Space(1)), s.Radius(t.Space(1)), s.Width(s.Fill))
	header.Style(s.Hover(s.Background(s.Palette.SurfaceHover)))
	header.Children(func() {
		ic := ui.Icon(iconChevronDown).Style(s.FontSize(14))
		if !a.connForm.TLSOpen {
			ic.Style(s.Rotate(-90))
		}
		ic.Style(s.TextColor(s.Palette.TextMuted))
		ui.Text(locales.ConnFormSSLSection())
		ui.Spacer()
		if !a.connForm.TLSOpen {
			if summary := a.connTLSSummary(); summary != "" {
				ui.Text(summary).Style(s.FontSize(11), s.TextColor(s.Palette.TextMuted))
			}
		}
	})
	header.OnClick(func() {
		a.connForm.TLSOpen = !a.connForm.TLSOpen
		a.bumpConnForm()
	})
	if !a.connForm.TLSOpen {
		return
	}
	// 展开的内容整体右缩进，与标题（箭头+文字）对齐成一组：一眼能看出这些
	// 控件属于 TLS 设置，而不是表单的其他字段。
	ui.Column().Style(s.Width(s.Fill), s.Gap(8), s.Padding(0, 0, 0, t.Space(4))).Children(func() {
		ui.Row().Style(s.Gap(12), s.Align(s.Center)).Children(func() {
			if showTLS {
				ui.Checkbox(a.connForm.TLS, locales.ConnFormSSL()).Tooltip(locales.ConnFormSSLTip())
			}
			ui.Checkbox(a.connForm.TLSInsecure, locales.ConnFormSSLInsecure()).
				Tooltip(locales.ConnFormSSLInsecureTip())
			ui.Spacer()
		})
		ui.TextInput(a.connForm.TLSCA).
			Placeholder(locales.ConnFormSSLCAPlaceholder()).Style(s.Radius(radius))
	})
}

// connTLSSummary 是折叠后的简短状态，避免展开才能看出是否配置过 TLS。
func (a *root) connTLSSummary() string {
	switch {
	case a.connForm.TLS.Peek():
		return locales.ConnFormSSLEnabled()
	case a.connForm.TLSCA.Peek() != "" || a.connForm.TLSInsecure.Peek():
		return locales.ConnFormSSLConfigured()
	}
	return ""
}

// connPasswordInput 是连接密码框：眼睛按钮叠在输入框内部右侧，
// 点击在隐藏与明文之间切换（Password 只在隐藏时调用）。
func (a *root) connPasswordInput(radius float32) {
	passwordSignalField(a.connForm.Pass, &a.connForm.ShowPass, radius,
		locales.ConnFormPassword(), locales.ConnFormPassword(), a.bumpConnForm)
}

// connKindRow 是左侧数据源类型的一行：走通用的侧边导航样式（无按钮外观、
// 行底分隔线、选中高亮）。
func (a *root) connKindRow(m engine.DriverMeta) {
	selected := a.connForm.Kind == m.Kind
	row := sideNavRow(m.Label, connKindIcon(m.Kind), connKindColor(m.Kind), selected)
	row.OnClick(func() {
		a.switchConnKind(m.Kind)
		a.bumpConnForm()
	})
}

func (a *root) deleteModal() {
	name := ""
	for _, p := range a.store.List() {
		if p.ID == a.connForm.Deleting {
			name = p.Name
		}
	}
	ui.Dialog(a.dialogFlag(&a.connForm.DeleteOpen), func(panel ui.Element) {
		ui.Text(locales.ConnDeleteTitle(name)).Style(s.FontWeight(s.Bold))
		ui.Text(locales.ConnDeleteHint()).Style(s.TextColor(s.Palette.TextMuted))
		if m := a.consoleMgr(); m != nil {
			if n := len(m.ConsolesOf(a.connForm.Deleting)); n > 0 {
				ui.Text(locales.ConnDeleteConsoles(n)).
					Style(s.TextColor(s.Palette.Danger))
			}
		}
		ui.Row().Style(s.Gap(8), s.Justify(s.End)).Children(func() {
			ui.Button(locales.CommonCancel()).OnClick(func() {
				a.setDialogFlag(&a.connForm.DeleteOpen, false)
			})
			ui.Button(locales.ConnDeleteButton()).OnClick(func() {
				a.removeConn(a.connForm.Deleting)
				a.connForm.Deleting = ""
				a.setDialogFlag(&a.connForm.DeleteOpen, false)
			})
		})
	})
}

// applyConnURL 解析连接弹窗顶部的 JDBC/URL 并填入表单；失败只提示，
// 不改动用户已经填好的字段。成功后会清空 URL 输入（通常含密码）。
func (a *root) applyConnURL() {
	raw := strings.TrimSpace(a.connForm.URL)
	if raw == "" {
		a.connForm.URLErr = ""
		return
	}
	p, err := app.ParseConnURL(raw)
	if err != nil {
		if errors.Is(err, app.ErrConnURLUnsupported) {
			a.connForm.URLErr = locales.ConnFormURLUnsupported()
		} else {
			a.connForm.URLErr = locales.ConnFormURLInvalid()
		}
		return
	}
	a.connForm.URLErr = ""
	a.connForm.Err = ""
	a.connForm.Kind = p.Kind
	a.initConnFields(p.Kind, nil, nil)
	a.connForm.Host.Set(p.Host)
	a.connForm.User.Set(p.User)
	a.connForm.Pass.Set(p.Password)
	a.connForm.DB.Set(p.Database)
	a.connForm.Path.Set(p.Path)
	a.connForm.Params.Set(p.Params)
	a.connForm.KeySep.Set("")
	a.connForm.TLS.Set(p.TLS)
	a.connProto = 0
	if meta := kindMeta(p.Kind); len(meta.Protocols) > 0 {
		a.connProto = connProtoIndexFor(p.Kind, p.Protocol)
	}
	a.connForm.Port.Set("")
	switch {
	case p.Port > 0:
		a.connForm.Port.Set(strconv.Itoa(p.Port))
	case len(kindMeta(p.Kind).Protocols) > 0:
		a.connForm.Port.Set(strconv.Itoa(connProtoPortFor(p.Kind, a.connProto)))
	case !kindMeta(p.Kind).LocalFile:
		if port := defaultPort(p.Kind); port > 0 {
			a.connForm.Port.Set(strconv.Itoa(port))
		}
	}
	if meta := kindMeta(p.Kind); meta.LocalFile {
		a.connForm.Host.Set("")
		a.connForm.User.Set("")
		a.connForm.Pass.Set("")
		a.connForm.DB.Set("")
		if !meta.DSNOptions {
			a.connForm.Params.Set("")
		}
	}
	if strings.TrimSpace(a.connForm.Name.Get()) == "" && p.Name != "" {
		a.connForm.Name.Set(p.Name)
	}
	a.connForm.ShowPass = false
	a.resetConnTest()
	a.connForm.URL = ""
	a.bumpConnForm()
}

// connFormProfile 把表单当前内容读成一份连接档案（只读，不落盘）：保存、测试连接
// 和复制连接信息都用它，免得三处各读一遍表单。
func (a *root) connFormProfile() (app.ConnProfile, error) {
	p := app.ConnProfile{ID: a.connForm.ID, Name: a.connForm.Name.Get(), Kind: a.connForm.Kind, Path: a.connForm.Path.Get(), FolderID: a.connForm.Folder.Peek()}
	// 插件字段表单在后续阶段接入；在此之前编辑连接必须保留已有 Options/Secrets。
	if p.ID != "" && a.store != nil {
		if old, ok := a.store.Get(p.ID); ok {
			p.Options = cloneOptions(old.Options)
			p.Secrets = cloneOptions(old.Secrets)
		}
	}
	sec := 0
	if t := strings.TrimSpace(a.connForm.Timeout.Get()); t != "" {
		n, err := strconv.Atoi(t)
		if err != nil {
			return p, errQueryTimeout()
		}
		if n < 0 || n > 86400 {
			return p, errors.New(locales.ConnTimeoutRange())
		}
		sec = n
	}
	p.QueryTimeout = sec
	p.GuardBlock = a.connForm.Guard.Get()
	p.AIContextStrict = a.connForm.AIStrict.Get()
	p.AIMaskColumns = splitMaskColumns(a.connForm.MaskColumns.Get())
	p.Tags = a.connTagFormList()
	meta := kindMeta(a.connForm.Kind)
	a.connFieldsProfile(&p, meta)
	if meta.LocalFile {
		if meta.DSNOptions {
			p.Params = strings.TrimSpace(a.connForm.Params.Get())
		}
		return p, nil
	}
	portText := a.connForm.Port.Get()
	if portText == "" {
		portText = strconv.Itoa(defaultPort(a.connForm.Kind))
	}
	port, err := strconv.Atoi(portText)
	if err != nil {
		return p, errPort()
	}
	p.Host = a.connForm.Host.Get()
	p.Port = port
	p.User = a.connForm.User.Get()
	p.Password = a.connForm.Pass.Get()
	p.Database = a.connForm.DB.Get()
	if kindMeta(a.connForm.Kind).NoDatabase {
		p.Database = ""
	}
	p.Params = strings.TrimSpace(a.connForm.Params.Get())
	if a.connForm.Kind == "redis" {
		p.KeySep = strings.TrimSpace(a.connForm.KeySep.Get())
	}
	p.TLS = a.connForm.TLS.Get()
	p.TLSCA = strings.TrimSpace(a.connForm.TLSCA.Get())
	p.TLSInsecure = a.connForm.TLSInsecure.Get()
	if meta := kindMeta(a.connForm.Kind); len(meta.Protocols) > 0 {
		p.Protocol = connProtoNameFor(a.connForm.Kind, a.connProto)
		if a.connForm.Kind == "clickhouse" && p.Protocol == "https" {
			p.TLS = true
		}
		if meta.DatabaseIndex && strings.EqualFold(p.Protocol, "cluster") {
			p.Database = ""
		}
	}
	return p, nil
}

// connProtoNameFor 把协议下拉的下标换成档案里的协议名。
func connProtoNameFor(kind string, idx int) string {
	meta := kindMeta(kind)
	if idx >= 0 && idx < len(meta.Protocols) {
		return meta.Protocols[idx]
	}
	return meta.DefaultProtocol
}

// connProtoIndexFor 是 connProtoNameFor 的反向：编辑连接时把档案读回下拉。
func connProtoIndexFor(kind, name string) int {
	meta := kindMeta(kind)
	name = strings.ToLower(name)
	for i, p := range meta.Protocols {
		if strings.ToLower(p) == name {
			return i
		}
	}
	return 0
}

// connProtoIndex 保留给 ClickHouse 旧调用点（测试与默认协议回填）。
func connProtoIndex(name string) int {
	return connProtoIndexFor("clickhouse", name)
}

// connProtoPortFor 返回某数据源某协议的默认端口；没有协议映射时退回默认端口。
func connProtoPortFor(kind string, idx int) int {
	meta := kindMeta(kind)
	if idx >= 0 && idx < len(meta.Protocols) {
		if p, ok := meta.ProtocolPorts[meta.Protocols[idx]]; ok {
			return p
		}
	}
	return meta.DefaultPort
}

// protocolLabels 把协议名转成下拉标签；HTTP/HTTPS 保持大写。
func protocolLabels(protocols []string) []string {
	out := make([]string, len(protocols))
	for i, p := range protocols {
		out[i] = protocolLabel(p)
	}
	return out
}

func protocolLabel(p string) string {
	switch strings.ToLower(p) {
	case "http", "https":
		return strings.ToUpper(p)
	case "":
		return p
	}
	return strings.ToUpper(p[:1]) + p[1:]
}

// applyConnProto 换协议后把端口跟着换成该协议的默认端口；用户自己填的端口不动。
func (a *root) applyConnProto() {
	kind := a.connForm.Kind
	meta := kindMeta(kind)
	if len(meta.Protocols) == 0 {
		return
	}
	port := strings.TrimSpace(a.connForm.Port.Get())
	old := false
	ports := []int{meta.DefaultPort}
	for _, p := range meta.ProtocolPorts {
		ports = append(ports, p)
	}
	for _, p := range ports {
		if port == "" || port == strconv.Itoa(p) {
			old = true
			break
		}
	}
	if old {
		a.connForm.Port.Set(strconv.Itoa(connProtoPortFor(kind, a.connProto)))
	}
	a.connForm.Err = ""
	a.resetConnTest()
}

// paramsPlaceholder 返回各数据源常用的连接参数示例。
func paramsPlaceholder(kind string) string {
	switch engine.Family(kind) {
	case "mysql":
		return locales.ParamsMySQL()
	case "postgres":
		return locales.ParamsPostgres()
	}
	switch kind {
	case "clickhouse":
		return locales.ParamsClickHouse()
	case "duckdb":
		return locales.ParamsDuckDB()
	case "rqlite":
		return locales.ParamsRqlite()
	case "redis":
		return locales.ParamsRedis()
	}
	return locales.ParamsDefault()
}

func (a *root) saveConnForm() {
	if a.store == nil {
		a.connForm.Err = locales.ConnStoreUnavailable()
		return
	}
	p, err := a.connFormProfile()
	if err != nil {
		a.connForm.Err = err.Error()
		return
	}
	var added app.ConnProfile
	if a.connForm.ID == "" {
		added, err = a.store.AddProfile(p)
	} else {
		old, had := a.store.Get(a.connForm.ID)
		err = a.store.Update(p)
		if err == nil && had && old.KeySep != p.KeySep {
			a.forgetKeyspace(p.ID)
		}
		if err == nil && had && app.MetaFingerprint(old) != app.MetaFingerprint(p) {
			// 目标库变了：关掉旧会话，旧元数据缓存与内存树都不再适用。
			a.closeMonitorsOf(p.ID)
			a.closeSession(p.ID, "connection changed")
			if a.mcp.Manager != nil {
				a.mcp.Manager.Forget(p.ID)
			}
			if a.session.Catalog != nil {
				a.session.Catalog.invalidate(p.ID)
			}
			if a.session.Err != nil {
				delete(a.session.Err, p.ID)
			}
			a.forgetConnMeta(p.ID)
		}
	}
	if err != nil {
		a.connForm.Err = err.Error()
		return
	}
	a.connForm.Open = false
	a.connForm.OpenSig.Set(false)
	a.resetConnTest()
	a.connChanged()
	if added.ID != "" {
		a.connectAsync(added, nil)
		a.openDefaultConsole(added.ID)
		if meta := kindMeta(added.Kind); meta.Caps.Has(engine.CapResources) && meta.Console == engine.SyntaxNone {
			a.openResourceTab(added)
		}
	}
}

// newDatabaseFile 让用户选一个新数据库文件路径；DuckDB 在首次打开时创建，
// SQLite/插件本地文件同样适用。
func (a *root) newDatabaseFile() {
	if a.headless() {
		return
	}
	kind := a.connForm.Kind
	title := locales.ChooseNewDatabaseFile()
	def := "database.db"
	filters := []mygo.FileFilter{
		{Name: "Database", Extensions: []string{"db", "sqlite", "sqlite3", "duckdb", "ddb"}},
	}
	switch kind {
	case "sqlite":
		filters = []mygo.FileFilter{{Name: "SQLite", Extensions: []string{"db", "sqlite", "sqlite3"}}}
	case "duckdb":
		def = "database.duckdb"
		filters = []mygo.FileFilter{{Name: "DuckDB", Extensions: []string{"duckdb", "ddb", "db"}}}
	}
	win := a.win
	go func() {
		path, err := mygo.Dialog.Save(mygo.SaveDialogOptions{
			Parent: win, Title: title, DefaultPath: def, Filters: filters,
		})
		if err != nil || path == "" {
			return
		}
		a.safeUpdateOnly(win, func() { a.connForm.Path.Set(path) })
	}()
}

func (a *root) browsePath() {
	if a.headless() {
		return
	}
	title := locales.ChooseDatabaseFile()
	filters := []mygo.FileFilter{
		{Name: "Database", Extensions: []string{"db", "sqlite", "sqlite3", "duckdb", "ddb"}},
	}
	if a.connForm.Kind == "sqlite" {
		title = locales.ChooseSQLiteDatabase()
		filters = []mygo.FileFilter{
			{Name: "SQLite", Extensions: []string{"db", "sqlite", "sqlite3"}},
		}
	}
	win := a.win
	go func() {
		paths, err := mygo.Dialog.Open(mygo.OpenDialogOptions{
			Parent:  win,
			Title:   title,
			Filters: filters,
		})
		if err != nil || len(paths) == 0 {
			return
		}
		a.safeUpdateOnly(win, func() { a.connForm.Path.Set(paths[0]) })
	}()
}

// defaultPort 返回各数据源的默认端口。
func defaultPort(kind string) int {
	return kindMeta(kind).DefaultPort
}

func splitMaskColumns(raw string) []string {
	return app.NormalizeAIMaskColumns(strings.Split(raw, ","))
}

// openNewConnForm 重置新建连接表单；folderID 为空表示根级。
func (a *root) openNewConnForm(folderID string) {
	a.connForm.Open, a.connForm.ID, a.connForm.Err = true, "", ""
	a.connForm.URL, a.connForm.URLErr = "", ""
	a.connForm.Kind = "sqlite"
	a.initConnFields("sqlite", nil, nil)
	a.connForm.Name.Set("")
	a.connForm.Path.Set("")
	a.connForm.Host.Set("")
	a.connForm.Port.Set("")
	a.connForm.User.Set("")
	a.connForm.Pass.Set("")
	a.connForm.DB.Set("")
	a.connForm.ShowPass = false
	a.connForm.Params.Set("")
	a.connForm.Timeout.Set("")
	a.connProto = 0
	a.connForm.TLSOpen = false
	a.connForm.TLS.Set(false)
	a.connForm.TLSCA.Set("")
	a.connForm.TLSInsecure.Set(false)
	a.connForm.Guard.Set(false)
	a.connForm.AIStrict.Set(false)
	a.connForm.MaskColumns.Set("")
	a.connForm.Folder.Set(folderID)
	a.resetConnTagForm()
	a.resetConnTest()
	a.connForm.OpenSig.Set(true)
	a.bumpConnForm()
}

func cloneOptions(in map[string]string) map[string]string {
	if len(in) == 0 {
		return nil
	}
	out := make(map[string]string, len(in))
	for k, v := range in {
		out[k] = v
	}
	return out
}
