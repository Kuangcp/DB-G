package ui

import (
	"bytes"
	"encoding/json"
	"encoding/xml"
	"fmt"
	"io"
	"strings"

	myeditor "github.com/egoist/mygo/ui/editor"

	"db-g/locales"
)

// 键值渲染格式：只影响展示，不改 Redis 里的值。文本是默认。
const (
	keyFormatText   = "text"
	keyFormatBinary = "binary"
	keyFormatJSON   = "json"
	keyFormatXML    = "xml"
)

// keyFormatOptions 是内容区右上角格式下拉的选项顺序。
func keyFormatOptions() []string {
	return []string{keyFormatText, keyFormatBinary, keyFormatJSON, keyFormatXML}
}

// keyFormatLabel 返回下拉里显示的名称；JSON/XML 是格式名，不翻译。
func keyFormatLabel(format string) string {
	switch format {
	case keyFormatBinary:
		return locales.KeyFormatBinary()
	case keyFormatJSON:
		return "JSON"
	case keyFormatXML:
		return "XML"
	default:
		return locales.KeyFormatText()
	}
}

// keyFormatView 按格式生成展示文本、语法高亮语言（空 = 不高亮）与失败提示。
// 解析失败时按文本回退，提示放在格式下拉左侧。
func keyFormatView(format, raw string, binary bool) (string, string, string) {
	switch format {
	case keyFormatBinary:
		return keyHexDump([]byte(raw)), "", ""
	case keyFormatJSON:
		if text, ok := keyPrettyJSON(raw); ok {
			return text, "json", ""
		}
		return keyFallbackText(raw, binary), "", locales.KeyFormatJSONInvalid()
	case keyFormatXML:
		if text, ok := keyPrettyXML(raw); ok {
			return text, "xml", ""
		}
		return keyFallbackText(raw, binary), "", locales.KeyFormatXMLInvalid()
	default:
		return keyFallbackText(raw, binary), "", ""
	}
}

// applyKeyViewMode 按当前选择的格式重建 string 值的只读视图。
// 编辑态（t.edit != nil）仍看原文，这里只动展示用的 state。
func (a *root) applyKeyViewMode(t *keyTab) {
	if t == nil || t.value == nil || t.value.Type != "string" {
		return
	}
	t.binary = !isTextBytes([]byte(t.stringRaw))
	text, lang, note := keyFormatView(t.viewMode.Peek(), t.stringRaw, t.binary)
	t.formatErr = note
	if t.stringView == nil {
		t.stringView = &myeditor.State{
			Buffer:       myeditor.NewBuffer(text),
			ReadOnly:     true,
			LineNumbers:  myeditor.LineNumbersOff,
			NoActiveLine: true,
			NoFolding:    true,
		}
	} else {
		t.stringView.Buffer.Reset(text)
	}
	t.stringView.Buffer.SetLanguage(myeditor.LanguageNamed(lang))
}

// keyFallbackText 是文本模式（以及 JSON/XML 解析失败时）展示的原文：
// 二进制内容按 \xNN 转义，避免把控制字符塞进编辑器。
func keyFallbackText(raw string, binary bool) string {
	if binary {
		return escapeControlChars(raw)
	}
	return raw
}

// keyHexDumpLimit 限制二进制视图的展开量，避免 1 MiB 的值渲成几 MB 文本。
const keyHexDumpLimit = 64 << 10

// keyHexDump 按 16 字节一行做 hex + ASCII 视图。
func keyHexDump(b []byte) string {
	truncated := len(b) > keyHexDumpLimit
	if truncated {
		b = b[:keyHexDumpLimit]
	}
	var sb strings.Builder
	for off := 0; off < len(b); off += 16 {
		end := min(off+16, len(b))
		fmt.Fprintf(&sb, "%08x  ", off)
		for i := 0; i < 16; i++ {
			if off+i < end {
				fmt.Fprintf(&sb, "%02x ", b[off+i])
			} else {
				sb.WriteString("   ")
			}
			if i == 7 {
				sb.WriteByte(' ')
			}
		}
		sb.WriteByte('|')
		for _, c := range b[off:end] {
			if c >= 0x20 && c < 0x7f {
				sb.WriteByte(c)
			} else {
				sb.WriteByte('.')
			}
		}
		sb.WriteString("|\n")
	}
	if truncated {
		sb.WriteString(locales.KeyBinaryDumpTruncated())
		sb.WriteByte('\n')
	}
	return sb.String()
}

// keyPrettyJSON 缩进一段 JSON；除正常 JSON 外，也接受被转义的 JSON，
// 例如 {\"name\":\"a\"}（先反转义再解析）和双重编码的字符串。
func keyPrettyJSON(raw string) (string, bool) {
	if text, ok := keyPrettyJSONText(raw, 0); ok {
		return text, true
	}
	var decoded string
	if err := json.Unmarshal([]byte(`"`+raw+`"`), &decoded); err != nil {
		return "", false
	}
	return keyPrettyJSONText(decoded, 1)
}

// keyPrettyJSONText 解析并缩进一份 JSON 文本。用 token 流自己排版，
// 保住对象键顺序、数字原文与 <>& 等字符（json.MarshalIndent 会排序键并转义 HTML）。
func keyPrettyJSONText(raw string, depth int) (string, bool) {
	s := strings.TrimSpace(raw)
	if s == "" {
		return "", false
	}
	dec := json.NewDecoder(strings.NewReader(s))
	dec.UseNumber()
	tok, err := dec.Token()
	if err != nil {
		return "", false
	}
	if inner, ok := tok.(string); ok {
		// 顶层是字符串：只允许整份输入就是一个 JSON 字符串。
		if _, err := dec.Token(); err != io.EOF {
			return "", false
		}
		// 双重编码：值是字符串，且内层也是 JSON。
		if depth < 2 {
			if text, ok := keyPrettyJSONText(inner, depth+1); ok {
				return text, true
			}
		}
		var b strings.Builder
		b.WriteString(jsonQuoted(inner))
		return b.String(), true
	}
	var b strings.Builder
	if err := writePrettyJSON(&b, dec, tok, 0); err != nil {
		return "", false
	}
	if _, err := dec.Token(); err != io.EOF {
		return "", false
	}
	return b.String(), true
}

// writePrettyJSON 按两个空格缩进写一个已读入的 JSON 值。
func writePrettyJSON(b *strings.Builder, dec *json.Decoder, tok json.Token, indent int) error {
	switch x := tok.(type) {
	case json.Delim:
		switch x {
		case '{':
			next, err := dec.Token()
			if err != nil {
				return err
			}
			if d, ok := next.(json.Delim); ok && d == '}' {
				b.WriteString("{}")
				return nil
			}
			b.WriteString("{\n")
			for {
				key, ok := next.(string)
				if !ok {
					return errJSONShape
				}
				b.WriteString(strings.Repeat("  ", indent+1))
				b.WriteString(jsonQuoted(key))
				b.WriteString(": ")
				val, err := dec.Token()
				if err != nil {
					return err
				}
				if err := writePrettyJSON(b, dec, val, indent+1); err != nil {
					return err
				}
				after, err := dec.Token()
				if err != nil {
					return err
				}
				if d, ok := after.(json.Delim); ok && d == '}' {
					b.WriteString("\n")
					b.WriteString(strings.Repeat("  ", indent))
					b.WriteByte('}')
					return nil
				}
				b.WriteString(",\n")
				next = after
			}
		case '[':
			next, err := dec.Token()
			if err != nil {
				return err
			}
			if d, ok := next.(json.Delim); ok && d == ']' {
				b.WriteString("[]")
				return nil
			}
			b.WriteString("[\n")
			for {
				b.WriteString(strings.Repeat("  ", indent+1))
				if err := writePrettyJSON(b, dec, next, indent+1); err != nil {
					return err
				}
				after, err := dec.Token()
				if err != nil {
					return err
				}
				if d, ok := after.(json.Delim); ok && d == ']' {
					b.WriteString("\n")
					b.WriteString(strings.Repeat("  ", indent))
					b.WriteByte(']')
					return nil
				}
				b.WriteString(",\n")
				next = after
			}
		}
		return errJSONShape
	case string:
		b.WriteString(jsonQuoted(x))
	case json.Number:
		b.WriteString(x.String())
	case bool:
		if x {
			b.WriteString("true")
		} else {
			b.WriteString("false")
		}
	case nil:
		b.WriteString("null")
	default:
		return errJSONShape
	}
	return nil
}

// errJSONShape 是 token 流不构成合法 JSON 时的内部错误。
var errJSONShape = fmt.Errorf("unexpected JSON token")

// jsonQuoted 把字符串写成 JSON 字面量，不转义 HTML 字符。
func jsonQuoted(s string) string {
	var b bytes.Buffer
	enc := json.NewEncoder(&b)
	enc.SetEscapeHTML(false)
	_ = enc.Encode(s)
	return strings.TrimSuffix(b.String(), "\n")
}

// keyPrettyXML 用 token 流重新缩进 XML；丢弃纯空白文本节点，
// 避免原文排版和新缩进叠加成空行。至少要有一个元素或声明才算 XML。
func keyPrettyXML(raw string) (string, bool) {
	dec := xml.NewDecoder(strings.NewReader(raw))
	var buf bytes.Buffer
	enc := xml.NewEncoder(&buf)
	enc.Indent("", "  ")
	sawMarkup := false
	for {
		tok, err := dec.Token()
		if err == io.EOF {
			break
		}
		if err != nil {
			return "", false
		}
		switch x := tok.(type) {
		case xml.StartElement:
			sawMarkup = true
		case xml.ProcInst:
			sawMarkup = true
		case xml.CharData:
			if strings.TrimSpace(string(x)) == "" {
				continue
			}
		}
		if err := enc.EncodeToken(tok); err != nil {
			return "", false
		}
	}
	if !sawMarkup {
		return "", false
	}
	if err := enc.Flush(); err != nil {
		return "", false
	}
	return buf.String(), true
}
