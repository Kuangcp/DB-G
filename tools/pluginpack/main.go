// Command pluginpack 把一个已构建的插件目录打成 .dbgp 包。
//
// 输入目录必须包含 manifest.json、entrypoint 与其它运行文件；工具会重新生成
// checksums.json（不包含自身与 signature.json），保留可执行位。
package main

import (
	"archive/zip"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

func main() {
	in := flag.String("in", "", "plugin directory")
	out := flag.String("out", "", "output .dbgp")
	target := flag.String("target", "", "optional goos/goarch to stamp into manifest (linux/amd64)")
	flag.Parse()
	if *in == "" || *out == "" {
		fmt.Fprintln(os.Stderr, "usage: pluginpack -in <dir> -out <file.dbgp> [-target os/arch]")
		os.Exit(2)
	}
	if err := pack(*in, *out, *target); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func pack(in, out, target string) error {
	entries, err := files(in)
	if err != nil {
		return err
	}
	var targetOS, targetArch string
	if target != "" {
		parts := strings.SplitN(target, "/", 2)
		if len(parts) != 2 || parts[0] == "" || parts[1] == "" {
			return fmt.Errorf("pluginpack: target must be os/arch, got %q", target)
		}
		targetOS, targetArch = parts[0], parts[1]
	}
	overrides := map[string][]byte{}
	if targetOS != "" {
		path := filepath.Join(in, "manifest.json")
		data, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		var m map[string]any
		if err := json.Unmarshal(data, &m); err != nil {
			return err
		}
		m["target"] = map[string]string{"os": targetOS, "arch": targetArch}
		if targetOS == "windows" {
			if entry, _ := m["entrypoint"].(string); entry != "" && !strings.HasSuffix(strings.ToLower(entry), ".exe") {
				m["entrypoint"] = entry + ".exe"
			}
		}
		clean, err := json.MarshalIndent(m, "", "  ")
		if err != nil {
			return err
		}
		overrides["manifest.json"] = append(clean, '\n')
	}
	sums := map[string]string{}
	for _, rel := range entries {
		if rel == "checksums.json" || rel == "signature.json" {
			continue
		}
		data, ok := overrides[rel]
		if !ok {
			data, err = os.ReadFile(filepath.Join(in, rel))
			if err != nil {
				return err
			}
		}
		sum := sha256.Sum256(data)
		sums[rel] = hex.EncodeToString(sum[:])
	}
	checksums, err := json.MarshalIndent(sums, "", "  ")
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(out), 0o755); err != nil {
		return err
	}
	f, err := os.Create(out)
	if err != nil {
		return err
	}
	zw := zip.NewWriter(f)
	for _, rel := range entries {
		if rel == "checksums.json" || rel == "signature.json" {
			continue
		}
		if err := addFile(zw, in, rel, overrides[rel]); err != nil {
			_ = f.Close()
			return err
		}
	}
	w, err := zw.CreateHeader(&zip.FileHeader{Name: "checksums.json", Method: zip.Deflate})
	if err != nil {
		_ = f.Close()
		return err
	}
	if _, err := w.Write(append(checksums, '\n')); err != nil {
		_ = f.Close()
		return err
	}
	if err := zw.Close(); err != nil {
		_ = f.Close()
		return err
	}
	return f.Close()
}

func files(root string) ([]string, error) {
	var out []string
	err := filepath.Walk(root, func(path string, info os.FileInfo, err error) error {
		if err != nil {
			return err
		}
		if info.IsDir() {
			return nil
		}
		rel, err := filepath.Rel(root, path)
		if err != nil {
			return err
		}
		rel = filepath.ToSlash(rel)
		if strings.HasPrefix(rel, "../") || rel == ".." {
			return fmt.Errorf("pluginpack: path escapes input: %s", rel)
		}
		out = append(out, rel)
		return nil
	})
	sort.Strings(out)
	return out, err
}

func addFile(zw *zip.Writer, root, rel string, override []byte) error {
	path := filepath.Join(root, filepath.FromSlash(rel))
	info, err := os.Stat(path)
	if err != nil {
		return err
	}
	h := &zip.FileHeader{Name: rel, Method: zip.Deflate}
	h.SetMode(info.Mode())
	w, err := zw.CreateHeader(h)
	if err != nil {
		return err
	}
	if override != nil {
		_, err = w.Write(override)
		return err
	}
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	defer f.Close()
	_, err = io.Copy(w, f)
	return err
}
