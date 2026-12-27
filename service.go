package main

import (
	"bytes"
	"encoding/json"
	"encoding/xml"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"time"
)

const label = "local.cron-up"

type app struct {
	home, data, config, stateFile, beat, log, plist, script string
	h                                                       herdr
}

func newApp(home string) app {
	data := filepath.Join(home, ".local/share/cron-up")
	hc, err := exec.LookPath("hc")
	if err != nil {
		hc = filepath.Join(home, ".local/bin/hc")
	}
	return app{
		home: home, data: data, config: filepath.Join(data, "config.json"), stateFile: filepath.Join(data, "state.json"), beat: filepath.Join(data, "heartbeat"),
		log:   filepath.Join(home, "Library/Logs/cron-up/launchd.out.log"),
		plist: filepath.Join(home, "Library/LaunchAgents/"+label+".plist"), script: filepath.Join(data, "cron-up-service"), h: herdr{hc},
	}
}
func (a app) ensure() error {
	for _, dir := range []string{a.data, filepath.Dir(a.log)} {
		if err := os.MkdirAll(dir, 0700); err != nil {
			return err
		}
		if err := os.Chmod(dir, 0700); err != nil {
			return err
		}
	}
	return nil
}

func (a app) load() (state, error) {
	s := state{}
	data, err := regular(a.stateFile)
	if os.IsNotExist(err) {
		return s, nil
	}
	if err != nil {
		return nil, err
	}
	if err = json.Unmarshal(data, &s); err != nil || s == nil {
		return nil, fmt.Errorf("状态文件异常，已保留 %s", a.stateFile)
	}
	return s, nil
}

func (a app) normalize(roots []string) ([]string, error) {
	if len(roots) == 0 {
		return nil, errors.New("扫描目录为空")
	}
	for i, v := range roots {
		v = strings.TrimSpace(v)
		if strings.HasPrefix(v, "~/") {
			v = filepath.Join(a.home, v[2:])
		}
		if !filepath.IsAbs(v) {
			return nil, fmt.Errorf("扫描目录须为绝对路径 %q", v)
		}
		roots[i] = filepath.Clean(v)
	}
	return roots, nil
}
func (a app) roots() ([]string, error) {
	data, err := regular(a.config)
	if os.IsNotExist(err) {
		return []string{filepath.Join(a.home, "space")}, nil
	}
	if err != nil {
		return nil, err
	}
	var cfg struct{ Roots []string }
	if err = json.Unmarshal(data, &cfg); err != nil {
		return nil, fmt.Errorf("配置异常：%w", err)
	}
	return a.normalize(cfg.Roots)
}

func xmlText(s string) string {
	var out bytes.Buffer
	xml.EscapeText(&out, []byte(s))
	return out.String()
}
func (a app) errLog() string { return filepath.Join(filepath.Dir(a.log), "launchd.err.log") }
func (a app) agent() []byte {
	return []byte(fmt.Sprintf(`<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0"><dict>
<key>Label</key><string>%s</string>
<key>ProgramArguments</key><array><string>%s</string></array>
<key>RunAtLoad</key><true/>
<key>StartInterval</key><integer>%d</integer>
<key>StandardErrorPath</key><string>%s</string>
</dict></plist>
`, label, xmlText(a.script), int(interval.Seconds()), xmlText(a.errLog())))
}
func intervalLine() string { return fmt.Sprintf("run interval = %d seconds", int(interval.Seconds())) }
func domain() string       { return fmt.Sprintf("gui/%d", os.Getuid()) }
func hasLine(status, want string) bool {
	for line := range strings.Lines(status) {
		if strings.TrimSpace(line) == want {
			return true
		}
	}
	return false
}
func (a app) ownsAgent(status string) bool {
	return hasLine(status, "program = "+a.script)
}
func (a app) sameAgent(status string, want []byte) bool {
	if !hasLine(status, intervalLine()) {
		return false
	}
	for line := range strings.Lines(status) {
		trimmed := strings.TrimSpace(line)
		if strings.HasPrefix(trimmed, "stdout path = ") {
			return false
		}
		if v, ok := strings.CutPrefix(trimmed, "stderr path = "); ok && v != a.errLog() {
			return false
		}
	}
	cur, err := regular(a.plist)
	return err == nil && bytes.Equal(cur, want)
}
func loaded() (string, bool) {
	b, err := command("/bin/launchctl", "print", domain()+"/"+label)
	return string(b), err == nil
}

// Use the stable Homebrew link so upgrades don't pin a Cellar version.
func stablePath(exe string) string {
	if prefix, _, ok := strings.Cut(exe, "/Cellar/cron-up/"); ok {
		link := filepath.Join(prefix, "bin/cron-up")
		if canonical(link) == canonical(exe) {
			return link
		}
	}
	return exe
}

func (a app) install(roots []string) error {
	if runtime.GOOS != "darwin" {
		return errors.New("安装需要 macOS")
	}
	var err error
	explicit := roots != nil
	if !explicit {
		roots, err = a.roots()
	} else {
		roots, err = a.normalize(roots)
	}
	if err != nil {
		return err
	}
	if _, err := exec.LookPath(a.h.path); err != nil {
		return errors.New("未找到 Herdr Core 的 hc 命令")
	}
	// An exclusive run.lock indicates a patrol that does not participate in flock.
	if _, err := os.Lstat(filepath.Join(a.data, "run.lock")); err == nil {
		return errors.New("检测到 run.lock，请确认巡检已结束后重试安装")
	} else if !os.IsNotExist(err) {
		return err
	}
	if _, err := a.load(); err != nil {
		return err
	}
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	status, running := loaded()
	if running && !a.ownsAgent(status) {
		return errors.New("已有同名服务使用其他入口，未覆盖")
	}
	if err = a.ensure(); err != nil {
		return err
	}
	if err = os.MkdirAll(filepath.Dir(a.plist), 0700); err != nil {
		return err
	}
	if _, err := os.Stat(a.config); explicit || os.IsNotExist(err) {
		if err = writeJSON(a.config, map[string]any{"roots": roots}); err != nil {
			return err
		}
	}
	script := "#!/bin/sh\nexport PATH=" + quote(filepath.Dir(a.h.path)) + ":/usr/bin:/bin:/usr/sbin:/sbin\nexec " + quote(stablePath(exe)) + " run\n"
	if err = atomic(a.script, []byte(script), 0700, nil); err != nil {
		return err
	}
	want := a.agent()
	if running && a.sameAgent(status, want) {
		// The previous installation already has this exact agent definition.
		if !hasLine(status, "state = running") {
			_, err = command("/bin/launchctl", "kickstart", domain()+"/"+label)
		}
		return err
	}
	if running {
		if _, err = command("/bin/launchctl", "bootout", domain()+"/"+label); err != nil {
			return err
		}
		for i := 0; ; i++ {
			if _, ok := loaded(); !ok {
				break
			}
			if i == 20 {
				return errors.New("旧服务尚未完全退出，请稍后重试 cron-up install")
			}
			time.Sleep(100 * time.Millisecond)
		}
	}
	if err = atomic(a.plist, want, 0600, nil); err != nil {
		return err
	}
	_, err = command("/bin/launchctl", "bootstrap", domain(), a.plist)
	return err
}

func (a app) uninstall() error {
	if runtime.GOOS != "darwin" {
		return errors.New("卸载需要 macOS")
	}
	if status, ok := loaded(); ok {
		if !a.ownsAgent(status) {
			return errors.New("服务入口不符，未卸载")
		}
		if _, err := command("/bin/launchctl", "bootout", domain()+"/"+label); err != nil {
			return err
		}
	}
	for _, path := range []string{a.plist, a.script} {
		if err := os.Remove(path); err != nil && !os.IsNotExist(err) {
			return err
		}
	}
	return nil
}
