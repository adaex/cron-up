package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/adaex/cron-up/internal/display"
)

const (
	space     = "cron-tasks"
	anchorDir = "/tmp/cron-tasks"
)

type terminal struct {
	Address, State, Cwd string
	Pid                 int
	CreatedMS           int64 `json:"created_ms"`
	Labels              map[string]string
	Status              struct{ State, App string }
	Foreground          struct {
		Name string
		Pid  int
	}
}
type entry struct {
	Pid         int    `json:"pid,omitempty"`
	Start       string `json:"procStart,omitempty"`
	Address     string `json:"herdr,omitempty"`
	Started     int64  `json:"startedAt,omitempty"`
	SessionID   string `json:"sessionId,omitempty"`
	ClaudePid   int    `json:"claudePid,omitempty"`
	ClaudeStart string `json:"claudeProcStart,omitempty"`
	Fails       int    `json:"fails,omitempty"`
	Cooldown    int64  `json:"cooldownUntil,omitempty"`
	Executor    string `json:"executor,omitempty"`
}
type state map[string]map[string]*entry

func command(name string, args ...string) ([]byte, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, name, args...)
	cmd.Env = append(os.Environ(), "LC_ALL=C", "LANG=C")
	data, err := cmd.Output()
	if ctx.Err() != nil {
		return nil, fmt.Errorf("%s 超时", name)
	}
	if e, ok := err.(*exec.ExitError); ok {
		return nil, fmt.Errorf("%s %w %s", name, err, strings.TrimSpace(string(e.Stderr)))
	}
	return data, err
}

type herdr struct {
	path string
}

func (h herdr) call(dst any, args ...string) error {
	data, err := command(h.path, args...)
	if err != nil {
		return err
	}
	if dst == nil {
		return nil
	}
	return json.Unmarshal(data, dst)
}

type summary struct{ Address, Cwd, State, Status, Where string }

func (h herdr) list(key, value string) ([]summary, error) {
	var r struct{ Terminals []summary }
	if err := h.call(&r, "ls", "--json", "--label", key+"="+value); err != nil {
		return nil, err
	}
	if r.Terminals == nil {
		return nil, errors.New("hc ls 返回异常")
	}
	return r.Terminals, nil
}

func (h herdr) get(addr string) (terminal, error) {
	var t terminal
	if addr == "" || strings.HasPrefix(addr, "-") || strings.Contains(addr, "/") {
		return t, errors.New("终端地址无效")
	}
	if err := h.call(&t, "get", "--json", addr); err != nil {
		return t, err
	}
	if t.Address != addr || t.State != "live" || t.Pid < 2 || t.Labels == nil {
		return t, fmt.Errorf("无法确认终端 %s 身份", addr)
	}
	return t, nil
}
func (t terminal) matches(dir, id string) bool {
	if t.Labels["herdr.space"] != space || canonical(t.Cwd) != canonical(dir) {
		return false
	}
	if id == "" {
		return t.Labels["cron-up-anchor"] == "1" && t.Labels["herdr.tab"] == "cron-tasks-anchor"
	}
	return t.Labels["cron-up"] == id && t.Labels["cron-up-anchor"] == ""
}
func fingerprint(pid int) (string, error) {
	if pid < 2 {
		return "", errors.New("PID 无效")
	}
	b, err := command("/bin/ps", "-p", strconv.Itoa(pid), "-o", "lstart=")
	if err != nil {
		return "", err
	}
	s := strings.TrimSpace(string(b))
	if s == "" {
		return "", errors.New("无法识别进程启动时间")
	}
	return s, nil
}

func (t terminal) record() (*entry, error) {
	start, err := fingerprint(t.Pid)
	if err != nil {
		return nil, err
	}
	return &entry{Pid: t.Pid, Address: t.Address, Start: start, Started: t.CreatedMS / 1000}, nil
}
func (h herdr) check(e *entry, dir, id string) (terminal, error) {
	t, err := h.get(e.Address)
	if err != nil {
		return t, err
	}
	if !t.matches(dir, id) || t.Pid != e.Pid || e.Start == "" {
		return t, errors.New("终端身份不符")
	}
	stamp, err := fingerprint(t.Pid)
	if err != nil || stamp != e.Start {
		return t, errors.New("终端进程已变化")
	}
	return t, nil
}
func (t terminal) shell() bool {
	return t.Status.State == "" && t.Status.App == "" && t.Foreground.Pid == t.Pid && t.Foreground.Name == "zsh"
}

// True when the originally registered Claude conversation has ended or switched
// to another session ID, leaving the terminal owned by whatever the user runs next.
func (p *patrol) detached(e *entry) bool {
	if e.SessionID == "" || e.ClaudePid < 2 {
		return false
	}
	if errors.Is(syscall.Kill(e.ClaudePid, 0), syscall.ESRCH) {
		return true
	}
	stamp, err := fingerprint(e.ClaudePid)
	if err != nil {
		return false
	}
	if e.ClaudeStart != "" && !sameStart(stamp, e.ClaudeStart) {
		return true
	}
	s, err := readSessionAt(p.home, e.ClaudePid, stamp)
	return err == nil && s.SessionID != e.SessionID
}

// A shell can outlive Claude. Never close a replacement conversation in the same terminal.
func (p *patrol) stop(e *entry, dir, id string, stalled bool) error {
	t, err := p.h.check(e, dir, id)
	if err != nil {
		return err
	}
	switch t.Status.State {
	case "idle", "done", "blocked":
		if stalled && t.Status.State != "blocked" {
			return fmt.Errorf("%s 缺少登记记录，保留已有对话", e.Address)
		}
		if t.Status.App != "claude-code" {
			return errors.New("前台不再是 Claude Code")
		}
	case "":
		if !stalled || !t.shell() {
			return errors.New("终端状态未知")
		}
	default:
		return errors.New("终端忙碌或状态未知")
	}
	if !stalled {
		if t.Foreground.Pid != e.ClaudePid || e.ClaudePid < 2 {
			return errors.New("前台进程已变化，保留终端")
		}
		s, err := readSession(p.home, e.ClaudePid)
		if err != nil || s.Cwd != dir || s.SessionID != e.SessionID || s.Start != e.ClaudeStart {
			return errors.New("Claude 会话身份无法确认，保留终端")
		}
	}
	var killed terminal
	if err := p.h.call(&killed, "kill", "--json", e.Address); err != nil {
		return err
	}
	if killed.State != "finished" {
		return fmt.Errorf("终端 %s 未退出", e.Address)
	}
	return nil
}

func quote(s string) string { return "'" + strings.ReplaceAll(s, "'", "'\"'\"'") + "'" }
func launchLine(model, prompt string) string {
	line := "claude"
	if model != "" {
		line += " --model " + quote(model)
	}
	if title := display.Title(prompt); title != "" {
		line += " --name " + quote(title)
	}
	return line
}

func (h herdr) start(dir, id, line string) (*entry, error) {
	args := []string{"run", "--json", "--bg", "--no-parent", "--cwd", dir, "--label", "herdr.space=" + space}
	if id == "" {
		args = append(args, "--label", "cron-up-anchor=1", "--label", "herdr.tab=cron-tasks-anchor")
	} else {
		args = append(args, "--label", "cron-up="+id)
	}
	var launched struct{ Address string }
	if err := h.call(&launched, append(args, "/bin/zsh")...); err != nil {
		return nil, err
	}
	t, err := h.get(launched.Address)
	if err != nil {
		return nil, err
	}
	if !t.matches(dir, id) {
		return nil, fmt.Errorf("新终端 %s 标签或路径不符", launched.Address)
	}
	e, err := t.record()
	if err != nil {
		return nil, err
	}
	// A send timeout can mean the command did arrive. Keep its identity for recovery.
	if err := h.call(nil, "send", t.Address, line); err != nil {
		return e, err
	}
	return e, nil
}

func (h herdr) anchor() error {
	list, err := h.list("cron-up-anchor", "1")
	if err != nil {
		return err
	}
	for _, item := range list {
		t, err := h.get(item.Address)
		if err != nil {
			return err
		}
		if t.matches(anchorDir, "") {
			return nil
		}
	}
	if err := os.Mkdir(anchorDir, 0700); err != nil && !os.IsExist(err) {
		return err
	}
	info, err := os.Lstat(anchorDir)
	if err != nil || !info.IsDir() || info.Mode().Perm()&0022 != 0 || info.Sys().(*syscall.Stat_t).Uid != uint32(os.Getuid()) {
		return errors.New("命名终端目录不可用")
	}
	_, err = h.start(anchorDir, "", "printf '\\033]0;%s\\a' cron-tasks-anchor")
	return err
}

type session struct {
	Pid                  int
	SessionID, Cwd, Kind string
	Start                string `json:"procStart"`
}
type process struct {
	parent int
	name   string
}

func processes() (map[int]process, error) {
	b, err := command("/bin/ps", "-axo", "pid=,ppid=,comm=")
	if err != nil {
		return nil, err
	}
	table := map[int]process{}
	for line := range strings.SplitSeq(string(b), "\n") {
		f := strings.Fields(line)
		if len(f) < 3 {
			continue
		}
		pid, _ := strconv.Atoi(f[0])
		ppid, _ := strconv.Atoi(f[1])
		table[pid] = process{ppid, filepath.Base(strings.Join(f[2:], " "))}
	}
	if len(table) == 0 {
		return nil, errors.New("无法读取进程表")
	}
	return table, nil
}

func sameStart(stamp, recorded string) bool {
	if recorded == stamp {
		return true
	}
	when, err := time.ParseInLocation(time.ANSIC, stamp, time.Local)
	return err == nil && recorded == when.UTC().Format(time.ANSIC)
}

// The registry stamp belongs to Claude, not the root shell. Claude may use UTC.
func readSessionAt(home string, pid int, stamp string) (session, error) {
	var s session
	data, err := regular(filepath.Join(home, ".claude/sessions", strconv.Itoa(pid)+".json"))
	if err != nil {
		return s, err
	}
	if json.Unmarshal(data, &s) != nil || s.Kind != "interactive" || s.Pid != pid || s.SessionID == "" || !filepath.IsAbs(s.Cwd) {
		return s, fmt.Errorf("Claude 会话登记异常，PID %d", pid)
	}
	if stamp == "" {
		stamp, err = fingerprint(pid)
		if err != nil {
			return s, err
		}
	}
	if !sameStart(stamp, s.Start) {
		return s, fmt.Errorf("Claude 启动时间不符，PID %d", pid)
	}
	s.Cwd = canonical(s.Cwd)
	return s, nil
}
func readSession(home string, pid int) (session, error) {
	return readSessionAt(home, pid, "")
}

// Follow only descendants of shells awaiting registration. Unrelated Claude
// processes need neither a registry read nor another ps call.
func (p *patrol) registrations() (map[int][]session, map[int]error, error) {
	table, err := processes()
	if err != nil {
		return nil, nil, err
	}
	byRoot := map[int][]session{}
	errs := map[int]error{}
	for _, v := range p.pending {
		byRoot[v.e.Pid] = nil
	}
	for pid, proc := range table {
		if !strings.Contains(strings.ToLower(proc.name), "claude") {
			continue
		}
		ancestor := proc.parent
		for i := 0; ancestor > 1 && i < 64; i++ {
			if _, wanted := byRoot[ancestor]; wanted {
				s, err := readSession(p.home, pid)
				if err == nil {
					byRoot[ancestor] = append(byRoot[ancestor], s)
				} else if !os.IsNotExist(err) {
					errs[ancestor] = err
					delete(byRoot, ancestor)
				}
				break
			}
			ancestor = table[ancestor].parent
		}
	}
	return byRoot, errs, nil
}
