package display

import (
	"path/filepath"
	"strings"
	"unicode"
	"unicode/utf8"
)

// Title 取第一条有可见内容的行，用作单行标题。
func Title(prompt string) string {
	const limit = 80
	const csi, osc, st = '\u009b', '\u009d', '\u009c'
	var title []rune
	var seq rune
	space := false
	for prompt != "" {
		var r rune
		r, prompt = terminalRune(prompt)
		switch {
		case strings.ContainsRune("\r\n\v\f\u0085\u2028\u2029", r):
			if len(title) > 0 {
				return string(title)
			}
			if seq == csi {
				seq = 0
			}
		case r == '\x18' || r == '\x1a': // CAN、SUB 取消当前控制序列
			seq = 0
		case seq != 0 && seq != csi: // 控制串连同内容一起跳过
			if r == st || (seq == osc && r == '\a') {
				seq = 0
			}
		case r == csi || strings.ContainsRune("\u0090\u0098\u009d\u009e\u009f", r):
			seq = r
		case seq == csi:
			if r >= '@' && r <= '~' {
				seq = 0
			}
		case unicode.IsSpace(r):
			space = len(title) > 0
		case unicode.IsPrint(r):
			if space {
				title = append(title, ' ')
				space = false
			}
			title = append(title, r)
			if len(title) > limit {
				title[limit-1] = '…'
				return string(title[:limit])
			}
		}
	}
	return string(title)
}

// terminalRune 把单字节、UTF-8 和 ESC 形式的 C1 控制码读成相同的 rune。
func terminalRune(text string) (rune, string) {
	r, n := utf8.DecodeRuneInString(text)
	rest := text[n:]
	if r == utf8.RuneError && text[0] >= 0x80 && text[0] <= 0x9f {
		return rune(text[0]), rest
	}
	if r != '\x1b' || rest == "" {
		return r, rest
	}
	if c := rest[0]; c >= '@' && c <= '_' {
		return rune(c) + 0x40, rest[1:]
	}
	// 其他 ESC 序列由零至多个中间字节和一个结束字节组成。
	for rest != "" && rest[0] >= ' ' && rest[0] <= '/' {
		rest = rest[1:]
	}
	if rest != "" && rest[0] >= '0' && rest[0] <= '~' {
		rest = rest[1:]
	}
	return r, rest
}

// Home 只替换完整的家目录前缀，保留其余路径的原貌。
func Home(path, home string) string {
	if !filepath.IsAbs(path) || !filepath.IsAbs(home) {
		return path
	}
	sep := string(filepath.Separator)
	home = strings.TrimRight(home, sep)
	switch {
	case path == home || path == home+sep:
		return "~"
	case strings.HasPrefix(path, home+sep):
		return "~" + path[len(home):]
	default:
		return path
	}
}
