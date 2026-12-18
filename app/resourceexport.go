package app

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"db-g/engine"
)

// ResourceExportProgress 是一次资源导出的累计进度。
type ResourceExportProgress struct {
	Keys  int
	Bytes int64
}

// ResourceExportResult 是一次资源导出的最终统计。
type ResourceExportResult struct {
	Keys  int
	Bytes int64
}

// WriteResourceExportFile 把资源导出结果写到文件：同目录临时文件 + 成功后原子重命名，
// 失败/取消删除临时文件。插件只返回原始字节，不接触宿主的文件路径。
func WriteResourceExportFile(ctx context.Context, path string, sess engine.Session,
	id engine.ResourceID, opts engine.ResourceExportOptions,
	progress func(ResourceExportProgress)) (ResourceExportResult, error) {
	if strings.TrimSpace(path) == "" {
		return ResourceExportResult{}, errors.New("export: empty path")
	}
	exporter, ok := sess.(engine.ResourceExporter)
	if !ok {
		return ResourceExportResult{}, errors.New("export: datasource does not support resource export")
	}
	if err := ctx.Err(); err != nil {
		return ResourceExportResult{}, err
	}
	dir := filepath.Dir(path)
	if dir != "." && dir != "" {
		if err := os.MkdirAll(dir, 0o700); err != nil {
			return ResourceExportResult{}, err
		}
	}
	f, err := os.CreateTemp(dir, filepath.Base(path)+".part-*")
	if err != nil {
		return ResourceExportResult{}, err
	}
	tmp := f.Name()
	if err := f.Chmod(0o600); err != nil {
		_ = f.Close()
		_ = os.Remove(tmp)
		return ResourceExportResult{}, err
	}
	okWrite := false
	defer func() {
		if !okWrite {
			_ = f.Close()
			_ = os.Remove(tmp)
		}
	}()

	var res ResourceExportResult
	cursor := ""
	seen := map[string]bool{}
	for {
		if err := ctx.Err(); err != nil {
			return res, err
		}
		page, err := exporter.ExportResource(ctx, id, cursor, opts)
		if err != nil {
			return res, err
		}
		if page == nil {
			return res, fmt.Errorf("export: nil page at cursor %q", cursor)
		}
		if len(page.Data) > 0 {
			n, err := f.Write(page.Data)
			res.Bytes += int64(n)
			if err != nil {
				return res, err
			}
		}
		res.Keys += page.Entries
		if progress != nil {
			progress(ResourceExportProgress{Keys: res.Keys, Bytes: res.Bytes})
		}
		if page.Done {
			break
		}
		if page.Next == "" {
			return res, fmt.Errorf("export: plugin did not return next cursor")
		}
		if seen[page.Next] {
			return res, fmt.Errorf("export: plugin repeated cursor")
		}
		seen[page.Next] = true
		cursor = page.Next
	}
	if err := f.Close(); err != nil {
		return res, err
	}
	if err := os.Rename(tmp, path); err != nil {
		return res, err
	}
	okWrite = true
	return res, nil
}
