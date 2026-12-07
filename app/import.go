package app

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"
	"time"

	"db-g/engine"
	"db-g/sql"
)

// ImportOptions 是 SQL 文件导入选项。
type ImportOptions struct {
	Kind            string
	Schema          string // 目标 schema/库；空 = 当前
	Passphrase      string // 加密文件必填
	ContinueOnError bool   // 默认遇错停止
}

// ImportProgress 是导入进度；回调必须节流。
type ImportProgress struct {
	Statements int64
	Bytes      int64
	TotalBytes int64
	Line       int
	Tables     int
}

// ImportResult 是一次导入的统计。
type ImportResult struct {
	Statements int64
	Bytes      int64
	Tables     int
	Failed     int
	Warnings   []string
}

// ImportError 带语句序号与行号，供 UI 定位。
type ImportError struct {
	Index int
	Line  int
	Err   error
}

func (e *ImportError) Error() string {
	return fmt.Sprintf("import: statement %d (line %d): %v", e.Index, e.Line, e.Err)
}
func (e *ImportError) Unwrap() error { return e.Err }

// ErrImportEmpty 表示文件里没有可执行的语句。
var ErrImportEmpty = errors.New("import: no SQL statements")

// ErrImportOpenTransaction 表示文件结束时事务仍未提交。
var ErrImportOpenTransaction = errors.New("import: uncommitted transaction at end of file")

// ImportSQLFile 自动识别明文/加密 SQL 文件，流式切分并执行。
func ImportSQLFile(ctx context.Context, path string, sess engine.Session, opt ImportOptions,
	progress func(ImportProgress)) (ImportResult, error) {
	if sess == nil {
		return ImportResult{}, errors.New("import: nil session")
	}
	f, err := os.Open(path)
	if err != nil {
		return ImportResult{}, err
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil {
		return ImportResult{}, err
	}
	var head [dumpMagicLen]byte
	n, _ := io.ReadFull(f, head[:])
	if _, err := f.Seek(0, io.SeekStart); err != nil {
		return ImportResult{}, err
	}
	src := &countingReader{r: f}
	var r io.Reader = src
	encrypted := n == len(head) && bytes.Equal(head[:], dumpMagic[:])
	if encrypted {
		dr, err := NewDecryptReader(src, opt.Passphrase)
		if err != nil {
			return ImportResult{}, err
		}
		r = dr
	}
	if opt.Schema != "" {
		if sw, ok := sess.(engine.SchemaSwitcher); ok {
			if err := sw.UseSchema(ctx, opt.Schema); err != nil {
				return ImportResult{}, err
			}
		}
	}
	splitter := sql.NewSplitter(opt.Kind, r)
	var res ImportResult
	var inTx bool
	last := time.Now()
	report := func(line int) {
		if progress != nil {
			progress(ImportProgress{Statements: res.Statements, Bytes: src.n, TotalBytes: st.Size(), Line: line, Tables: res.Tables})
		}
	}
	report(0)
	for {
		if err := ctx.Err(); err != nil {
			if inTx {
				_ = rollbackImport(sess)
			}
			return res, err
		}
		stmt, err := splitter.Next()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			if inTx {
				_ = rollbackImport(sess)
			}
			return res, err
		}
		word, second := statementWords(stmt.Text)
		if isTxControl(word) {
			if (word == "COMMIT" || word == "ROLLBACK") && !inTx {
				res.Warnings = append(res.Warnings, fmt.Sprintf("line %d: %s without an open transaction; statement skipped", stmt.Line, word))
				continue
			}
			if opt.Kind == "rqlite" {
				res.Warnings = append(res.Warnings, fmt.Sprintf("line %d: rqlite does not support transactions; statement skipped", stmt.Line))
				continue
			}
			if _, err := sess.RunStatement(ctx, stmt.Text); err != nil {
				if opt.ContinueOnError {
					if inTx {
						_ = rollbackImport(sess)
						inTx = false
					}
					res.Failed++
					res.Warnings = append(res.Warnings, fmt.Sprintf("line %d: %v", stmt.Line, err))
					continue
				}
				if inTx {
					_ = rollbackImport(sess)
				}
				return res, &ImportError{Index: stmt.Index, Line: stmt.Line, Err: err}
			}
			switch word {
			case "BEGIN", "START":
				inTx = true
			case "COMMIT", "ROLLBACK":
				inTx = false
			}
			res.Statements++
			if time.Since(last) >= 200*time.Millisecond {
				last = time.Now()
				report(stmt.Line)
			}
			continue
		}
		if opt.Kind == "rqlite" && word == "PRAGMA" && strings.Contains(strings.ToLower(second), "foreign_keys") {
			res.Warnings = append(res.Warnings, fmt.Sprintf("line %d: rqlite does not persist connection PRAGMAs; statement skipped", stmt.Line))
			continue
		}
		if _, err := sess.RunStatement(ctx, stmt.Text); err != nil {
			if opt.ContinueOnError {
				if inTx {
					_ = rollbackImport(sess)
					inTx = false
				}
				res.Failed++
				res.Warnings = append(res.Warnings, fmt.Sprintf("line %d: %v", stmt.Line, err))
				continue
			}
			if inTx {
				_ = rollbackImport(sess)
			}
			return res, &ImportError{Index: stmt.Index, Line: stmt.Line, Err: err}
		}
		res.Statements++
		if word == "CREATE" && (second == "TABLE" || second == "TEMP" || second == "TEMPORARY") {
			res.Tables++
		}
		if time.Since(last) >= 200*time.Millisecond || res.Statements%500 == 0 {
			last = time.Now()
			report(stmt.Line)
		}
	}
	res.Bytes = src.n
	if inTx {
		_ = rollbackImport(sess)
		return res, ErrImportOpenTransaction
	}
	if res.Statements == 0 && res.Failed == 0 {
		return res, ErrImportEmpty
	}
	report(0)
	return res, nil
}

func rollbackImport(sess engine.Session) error {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	_, err := sess.RunStatement(ctx, "ROLLBACK")
	return err
}

func statementWords(text string) (first, second string) {
	toks := sql.LexCode(text)
	for _, tok := range toks {
		if tok.Kind != sql.LexWord {
			continue
		}
		if first == "" {
			first = strings.ToUpper(tok.Text)
			continue
		}
		second = strings.ToUpper(tok.Text)
		break
	}
	return first, second
}

func isTxControl(word string) bool {
	switch word {
	case "BEGIN", "COMMIT", "ROLLBACK", "START":
		return true
	}
	return false
}

type countingReader struct {
	r io.Reader
	n int64
}

func (c *countingReader) Read(p []byte) (int, error) {
	n, err := c.r.Read(p)
	c.n += int64(n)
	return n, err
}
