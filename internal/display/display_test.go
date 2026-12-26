package display

import (
	"strings"
	"testing"
)

func TestTitle(t *testing.T) {
	full := strings.Repeat("猫🐈", 40)
	for _, tt := range []struct{ name, prompt, want string }{
		{"无内容", "\n\t\u3000\x1b[31m\u200b\r\n", ""},
		{"首条可见行", "\r\n\u200b\n  修复\t \u00a0问题 🐈  \r\n后续私密内容", "修复 问题 🐈"},
		{"单独回车", "第一行\r第二行", "第一行"},
		{"Unicode 换行", "\u2028\u0085第一行\u2029第二行", "第一行"},
		{"控制与格式字符", "a\x00\b\x7f\u200b\u202e\u2066\ufeffb", "ab"},
		{"保留原文符号", "👋🏽 '$HOME' `date`", "👋🏽 '$HOME' `date`"},
		{"终端样式", "\x1b[1;32m绿\u009b0m\x9b2K色\x1b(B", "绿色"},
		{"终端链接", "\x1b]8;;https://example.invalid\x1b\\链接\x1b]8;;\a", "链接"},
		{"跨行控制串", "\u0090隐藏\n仍隐藏\u009c显示", "显示"},
		{"控制串内换行也截止", "标题\x1b]0;隐藏\n隐藏\a下一行", "标题"},
		{"恰好八十个 rune", full + "\t \n下一行", full},
		{"超过八十个 rune", full + "字", strings.Repeat("猫🐈", 39) + "猫…"},
		{"空格计入长度", strings.Repeat("字", 79) + "\t好", strings.Repeat("字", 79) + "…"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			if got := Title(tt.prompt); got != tt.want {
				t.Errorf("Title(%q) = %q，期望 %q", tt.prompt, got, tt.want)
			}
		})
	}
}

func TestHome(t *testing.T) {
	for _, tt := range []struct{ name, path, home, want string }{
		{"家目录本身", "/home/me", "/home/me", "~"},
		{"尾随分隔符", "/home/me/", "/home/me/", "~"},
		{"子目录", "/home/me/工作/代码", "/home/me/", "~/工作/代码"},
		{"相邻目录", "/home/me2/工作", "/home/me", "/home/me2/工作"},
		{"其他位置", "/etc/hosts", "/home/me", "/etc/hosts"},
		{"保留路径后缀", "/home/me/link/../file", "/home/me", "~/link/../file"},
		{"根作为家目录", "/tmp", "/", "~/tmp"},
		{"根目录本身", "/", "/", "~"},
		{"相对路径", "home/me/工作", "/home/me", "home/me/工作"},
		{"相对家目录", "/home/me", "home/me", "/home/me"},
		{"无家目录", "/home/me", "", "/home/me"},
		{"空路径", "", "/home/me", ""},
	} {
		t.Run(tt.name, func(t *testing.T) {
			if got := Home(tt.path, tt.home); got != tt.want {
				t.Errorf("Home(%q, %q) = %q，期望 %q", tt.path, tt.home, got, tt.want)
			}
		})
	}
}
