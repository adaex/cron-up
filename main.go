package main

import (
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"sort"
	"strings"
	"time"

	"github.com/adaex/cron-up/internal/display"
)

//go:embed VERSION
var release string

const help = `cron-up 为 Claude Code 持久定时任务预热独立交互会话

  cron-up                       查看服务、任务数量和接下来的安排
  cron-up list                  列出任务、模型与 Herdr 地址
  cron-up logs [-f]             查看或跟随巡检日志
  cron-up run                   立即巡检一次
  cron-up install [--roots 路径列表]  启用每五分钟巡检，多个绝对路径用逗号分隔
  cron-up uninstall             停止巡检，保留任务、终端和本地数据
  cron-up version               显示版本

首次安装默认扫描 ~/space 及其下三层，安装前请确认这些目录都可信
查看终端可使用 hc read <地址> 或 hc attach <地址>
`

func main() {
	home, err := os.UserHomeDir()
	if err == nil {
		err = newApp(home).cli(os.Args[1:], os.Stdout)
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "cron-up", err)
		os.Exit(1)
	}
}
func (a app) cli(args []string, out io.Writer) error {
	if len(args) == 0 {
		return a.show(out, false)
	}
	if len(args) == 1 {
		switch args[0] {
		case "help", "--help", "-h":
			fmt.Fprint(out, help)
			return nil
		case "version", "--version", "-v":
			fmt.Fprintln(out, "cron-up", strings.TrimSpace(release))
			return nil
		case "list":
			return a.show(out, true)
		case "run":
			return a.run()
		case "install":
			return a.install(nil)
		case "uninstall":
			return a.uninstall()
		}
	}
	if len(args) == 3 && args[0] == "install" && args[1] == "--roots" {
		return a.install(strings.Split(args[2], ","))
	}
	if len(args) == 2 && args[0] == "install" && strings.HasPrefix(args[1], "--roots=") {
		return a.install(strings.Split(strings.TrimPrefix(args[1], "--roots="), ","))
	}
	if args[0] == "logs" && (len(args) == 1 || len(args) == 2 && args[1] == "-f") {
		argv := []string{"-n", "80"}
		if len(args) == 2 {
			argv = append(argv, "-F")
		}
		cmd := exec.Command("/usr/bin/tail", append(argv, a.log)...)
		cmd.Stdout = out
		cmd.Stderr = os.Stderr
		return cmd.Run()
	}
	return errors.New("参数无效，请运行 cron-up --help")
}
func (a app) health(out io.Writer, now time.Time) {
	status, ok := loaded()
	msg := "未加载"
	if ok {
		msg = "已加载"
		for line := range strings.Lines(status) {
			if v, ok := strings.CutPrefix(strings.TrimSpace(line), "last exit code = "); ok {
				msg += "，上次退出码 " + v
			}
		}
		if !a.ownsAgent(status) {
			msg += "，入口异常"
		} else if !a.sameAgent(status, a.agent()) {
			msg += "，配置需更新（请运行 cron-up install）"
		}
	}
	b, _ := os.ReadFile(a.beat)
	var beat struct{ RanAt int64 }
	last := "暂无记录"
	if json.Unmarshal(b, &beat) == nil && beat.RanAt > 0 {
		t := time.Unix(beat.RanAt, 0)
		last = t.Format("01-02 15:04:05")
		if now.Sub(t) > 2*interval {
			last += "（超过两轮）"
		}
	}
	fmt.Fprintf(out, "cron-up %s  ·  %s  ·  上次巡检 %s\n", strings.TrimSpace(release), msg, last)
	if terms, err := a.h.list("herdr.space", space); err != nil {
		fmt.Fprintln(out, "Herdr 不可用", err)
	} else {
		for _, term := range terms {
			if term.Where != "" && !strings.HasPrefix(term.Where, space+" / ") {
				fmt.Fprintf(out, "Herdr 分组 %s，当前显示为 %s，可在 App 中将空间命名为 %s\n", space, display.Title(strings.Split(term.Where, " / ")[0]), space)
				break
			}
		}
	}
}

func (a app) show(out io.Writer, all bool) error {
	roots, err := a.roots()
	if err != nil {
		return err
	}
	s, err := a.load()
	if err != nil {
		return err
	}
	ws, err := scan(roots)
	now := time.Now()
	if !all {
		a.health(out, now)
	}
	type row struct {
		slot time.Time
		line string
		warn bool
	}
	var rows []row
	for _, w := range ws {
		model := w.model
		if model == "" {
			model = "默认"
		}
		for _, t := range w.tasks {
			slot, _ := t.window(now)
			when := "无安排"
			if !slot.IsZero() {
				when = slot.Format("2006-01-02 15:04")
				if slot.Before(now) && t.once() {
					when += " 待补"
				}
			}
			kind := "周期"
			if t.once() {
				kind = "单次"
			}
			addr := "—"
			warn := false
			if e := s[w.dir][t.ID]; e != nil {
				if e.Address != "" {
					addr = e.Address
				}
				if e.Cooldown > now.Unix() {
					addr = "冷却至 " + time.Unix(e.Cooldown, 0).Format("15:04")
					warn = true
				}
				if e.Pid > 1 && e.SessionID == "" {
					addr += " 等待登记"
				}
			}
			if t.invalid != "" {
				when = t.invalid
				warn = true
			}
			if w.configErr != nil {
				model = w.configErr.Error()
				warn = true
			}
			line := fmt.Sprintf("%s  %s  %s  %s  %s  %s  %s", when, kind, display.Home(w.dir, a.home), display.Title(t.ID), display.Title(model), display.Title(addr), display.Title(t.Prompt))
			if all {
				line += "  [" + display.Title(t.Cron) + "]"
			}
			rows = append(rows, row{slot, line, warn})
		}
	}
	sort.SliceStable(rows, func(i, j int) bool {
		if rows[i].slot.IsZero() != rows[j].slot.IsZero() {
			return !rows[i].slot.IsZero()
		}
		return rows[i].slot.Before(rows[j].slot)
	})
	fmt.Fprintf(out, "%d 个工作区，%d 条任务\n", len(ws), len(rows))
	if len(rows) > 0 {
		fmt.Fprintln(out, "设定时间  类型  工作区  ID  工作区模型  Herdr  任务")
	}
	for i, r := range rows {
		if all || i < 5 || r.warn {
			fmt.Fprintln(out, r.line)
		}
	}
	return err
}
