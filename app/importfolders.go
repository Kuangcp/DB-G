package app

import "strings"

// folderPathBuilder 把外部工具的分组路径（"a/b/c"）落成 DB-G 的嵌套文件夹。
// 同层同名文件夹复用已有记录，所以重复导入不会重建目录。
type folderPathBuilder struct {
	store *ConnStore
	ids   map[string]string // 完整路径 → 文件夹 ID
}

func newFolderPathBuilder(store *ConnStore) *folderPathBuilder {
	return &folderPathBuilder{store: store, ids: map[string]string{}}
}

// ensure 创建或复用路径上的每一级文件夹，返回最深一级的 ID。
// 创建失败时返回已建到的父级、失败的段名与错误，调用方仍可把连接放进父级。
func (b *folderPathBuilder) ensure(path string) (id, failedPart string, err error) {
	if b.store == nil {
		return "", "", nil
	}
	parent, prefix := "", ""
	for _, part := range strings.Split(path, "/") {
		part = strings.TrimSpace(part)
		if part == "" {
			continue
		}
		if prefix == "" {
			prefix = part
		} else {
			prefix += "/" + part
		}
		if known, ok := b.ids[prefix]; ok {
			parent = known
			continue
		}
		if f, ok := b.store.FolderByName(parent, part); ok {
			b.ids[prefix] = f.ID
			parent = f.ID
			continue
		}
		f, err := b.store.AddFolder(part, parent)
		if err != nil {
			return parent, part, err
		}
		b.ids[prefix] = f.ID
		parent = f.ID
	}
	return parent, "", nil
}
