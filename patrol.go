package main

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"syscall"
	"time"
)

const (
	grace      = 3 * time.Minute
	waitBudget = 24 * time.Second
	retryDelay = 3 * time.Second
	cooldown   = 30 * time.Minute
	maxFails   = 3
)

func (e *entry) fail(now time.Time) {
	fails := e.Fails + 1
	if e.Started == 0 || now.Sub(time.Unix(e.Started, 0)) >= cooldown {
		fails = 1
	}
	*e = entry{Started: now.Unix(), Fails: fails}
	if fails >= maxFails {
		e.Cooldown = now.Add(cooldown).Unix()
	}
}

type pending struct {
	w *workspace
	t *task
	e *entry
}
type patrol struct {
	home          string
	h             herdr
	state         state
	now           time.Time
	pending       []pending
	logf          func(string, ...any)
	save          func(*workspace) error
	checkedAnchor bool
	problems      []error
}

func (p *patrol) warn(err error) {
	p.logf("警告 %v", err)
	p.problems = append(p.problems, err)
}

// Inspect live terminals only when launching, recovering a record, or changing IDs.
func (h herdr) find(dir, id string) (*entry, error) {
	items, err := h.list("cron-up", id)
	if err != nil {
		return nil, err
	}
	var found *entry
	for _, item := range items {
		if canonical(item.Cwd) != dir {
			continue
		}
		t, err := h.get(item.Address)
		if err != nil {
			return nil, err
		}
		if !t.matches(dir, id) || found != nil {
			return nil, errors.New("无法唯一确认已有终端")
		}
		found, err = t.record()
		if err != nil {
			return nil, err
		}
	}
	return found, nil
}

func (p *patrol) reserved(w *workspace) (map[string]bool, error) {
	taken := map[string]bool{}
	for id, e := range p.state[w.dir] {
		if e != nil && e.Address != "" {
			taken[id] = true
		}
	}
	items, err := p.h.list("herdr.space", space)
	if err != nil {
		return nil, err
	}
	for _, item := range items {
		if canonical(item.Cwd) != w.dir {
			continue
		}
		t, err := p.h.get(item.Address)
		if err != nil {
			return nil, err
		}
		taken[t.Labels["cron-up"]] = true
	}
	return taken, nil
}

func (p *patrol) workspace(w *workspace) {
	bucket := p.state[w.dir]
	if bucket == nil {
		bucket = map[string]*entry{}
		p.state[w.dir] = bucket
	}
	var reserved map[string]bool
	if w.needsIDs() {
		var err error
		reserved, err = p.reserved(w)
		if err != nil {
			p.warn(fmt.Errorf("%s 暂缓改号：%w", w.dir, err))
		}
	}
	if w.maintain(reserved, p.logf) {
		if err := w.save(); err != nil {
			p.warn(err)
			return
		}
	}
	if w.configErr != nil {
		p.warn(fmt.Errorf("%s 暂停预热：%w", w.dir, w.configErr))
		return
	}
	keep := map[string]bool{}
	for _, t := range w.tasks {
		keep[t.ID] = true
		if t.invalid != "" {
			p.warn(fmt.Errorf("%s %q：%s", w.dir, t.ID, t.invalid))
			continue
		}
		e := bucket[t.ID]
		if e == nil {
			e = &entry{}
			bucket[t.ID] = e
		}
		if err := p.prepare(w, t, e); err != nil {
			p.warn(fmt.Errorf("%s %q：%w", w.dir, t.ID, err))
		}
		if *e == (entry{}) {
			delete(bucket, t.ID)
		}
	}
	// A deleted task or completed one-shot leaves its terminal available for reading.
	for id := range bucket {
		if !keep[id] {
			delete(bucket, id)
		}
	}
}

// A recycled PID is a dead generation. A lookup failure is not proof of death.
func sameProcess(e *entry) bool {
	if errors.Is(syscall.Kill(e.Pid, 0), syscall.ESRCH) {
		return false
	}
	if e.Start == "" {
		return true
	}
	stamp, err := fingerprint(e.Pid)
	return err != nil || stamp == e.Start
}

func (p *patrol) prepare(w *workspace, t *task, e *entry) error {
	if e.Executor != "" && e.Executor != "claude" {
		return errors.New("任务状态中的执行器与 Claude Code 不匹配，已保留终端，请检查 state.json")
	}
	now := p.now
	_, want := t.window(now)
	if !want && e.Pid > 1 && e.SessionID != "" {
		if errors.Is(syscall.Kill(e.Pid, 0), syscall.ESRCH) {
			*e = entry{}
		}
		return nil
	}
	if e.Pid > 1 && !sameProcess(e) {
		if e.SessionID == "" {
			e.fail(now)
		} else {
			*e = entry{}
		}
	}
	if e.Pid < 2 {
		if e.Cooldown > now.Unix() {
			return nil
		}
		if e.Cooldown > 0 || now.Unix()-e.Started >= int64(cooldown.Seconds()) {
			*e = entry{}
		}
	}
	if !want && e.Pid < 2 {
		return nil
	}
	if e.Pid > 1 {
		current, err := p.h.check(e, w.dir, t.ID)
		if err != nil {
			return err
		}
		if p.detached(e) {
			// Leave the terminal and any replacement session to the user. Remove only our task label.
			if err := p.h.call(nil, "label", e.Address, "cron-up="); err != nil {
				return err
			}
			p.logf("%s %s 原会话已离开，保留终端 %s", w.dir, t.ID, e.Address)
			*e = entry{}
		} else if e.SessionID != "" && t.rotate(e.Started, now) {
			switch current.Status.State {
			case "idle", "done", "blocked":
				if err := p.stop(e, w.dir, t.ID, false); err != nil {
					return err
				}
				p.logf("%s %s 上一代已退出 %s", w.dir, t.ID, e.Address)
				*e = entry{}
			default:
				return nil
			}
		}
	}
	if e.Pid < 2 {
		old, err := p.h.find(w.dir, t.ID)
		if err != nil {
			return err
		}
		if old != nil {
			*e = *old
			p.logf("%s %s 恢复终端 %s", w.dir, t.ID, e.Address)
		} else {
			if !p.checkedAnchor {
				p.checkedAnchor = true
				if err := p.h.anchor(); err != nil {
					p.logf("命名终端异常 %v", err)
				}
			}
			fresh, err := p.h.start(w.dir, t.ID, launchLine(w.model, t.Prompt))
			if fresh == nil {
				e.fail(now)
				return err
			}
			fresh.Fails = e.Fails
			*e = *fresh
			p.logf("%s %s 预热 %s", w.dir, t.ID, e.Address)
			if err != nil {
				p.pending = append(p.pending, pending{w, t, e})
				return fmt.Errorf("终端 %s 未确认收到启动命令，继续等待登记：%w", e.Address, err)
			}
		}
	}
	owned := e.SessionID != "" && t.CreatedBySessionID == e.SessionID && t.CreatedByPid == e.ClaudePid && t.CreatedByProcStart == e.ClaudeStart
	if owned && e.ClaudePid > 1 && syscall.Kill(e.ClaudePid, 0) == nil {
		return nil
	}
	p.pending = append(p.pending, pending{w, t, e})
	return nil
}

func (p *patrol) bind(reg map[int][]session, errs map[int]error, final bool) {
	remaining := p.pending[:0]
	claims := map[*workspace][]pending{}
	for _, item := range p.pending {
		w, t, e := item.w, item.t, item.e
		if err := errs[e.Pid]; err != nil {
			if final {
				p.warn(fmt.Errorf("%s：%w", e.Address, err))
			} else {
				remaining = append(remaining, item)
			}
			continue
		}
		sessions, known := reg[e.Pid]
		if !known {
			continue
		}
		if len(sessions) > 1 || len(sessions) == 1 && sessions[0].Cwd != w.dir {
			p.warn(fmt.Errorf("%s 会话归属不明确，保留原状", e.Address))
			continue
		}
		if len(sessions) == 0 {
			if e.SessionID != "" {
				p.warn(fmt.Errorf("%s 已登记会话不在场，保护终端", e.Address))
				continue
			}
			if e.Started > 0 && p.now.Sub(time.Unix(e.Started, 0)) >= grace {
				if err := p.stop(e, w.dir, t.ID, true); err != nil {
					p.warn(err)
					continue
				}
				p.logf("%s %s 登记超时 %s", w.dir, t.ID, e.Address)
				e.fail(p.now)
			} else {
				remaining = append(remaining, item)
			}
			continue
		}
		s := sessions[0]
		current, err := p.h.check(e, w.dir, t.ID)
		if err != nil {
			p.warn(err)
			continue
		}
		if e.SessionID != "" && e.SessionID != s.SessionID {
			p.warn(fmt.Errorf("%s 前台会话已变化", e.Address))
			continue
		}
		if (current.Status.App != "" && current.Status.App != "claude-code") ||
			(current.Foreground.Pid != 0 && current.Foreground.Pid != s.Pid) {
			if final {
				p.warn(fmt.Errorf("%s 前台会话已变化", e.Address))
			} else {
				remaining = append(remaining, item)
			}
			continue
		}
		e.SessionID, e.ClaudePid, e.ClaudeStart = s.SessionID, s.Pid, s.Start
		e.Fails, e.Cooldown = 0, 0
		if _, want := t.window(p.now); want {
			claims[w] = append(claims[w], item)
		}
	}
	p.pending = remaining
	for w, items := range claims {
		if err := p.assign(w, items); err != nil {
			p.warn(fmt.Errorf("%s：%w", w.dir, err))
		}
	}
}

// A different task can fire while we wait for Claude. Apply ownership to the
// latest file only if that specific task is unchanged. save rechecks the file.
func (p *patrol) assign(w *workspace, items []pending) error {
	save := (*workspace).save
	if p.save != nil {
		save = p.save
	}
	for attempt := 0; len(items) > 0; attempt++ {
		fresh, err := readWorkspace(w.dir)
		if err != nil {
			return err
		}
		if fresh.configErr != nil || fresh.model != w.model {
			return errors.New("等待登记期间工作区配置已变化，跳过归属更新")
		}
		current := map[string]*task{}
		for _, t := range fresh.tasks {
			if t.invalid == "" {
				current[t.ID] = t
			}
		}
		var changed []pending
		for _, item := range items {
			t := current[item.t.ID]
			if t == nil || !t.sameContent(item.t) {
				p.warn(fmt.Errorf("%s 任务 %q 已变化，跳过归属更新", w.dir, item.t.ID))
				continue
			}
			if t.own(session{SessionID: item.e.SessionID, Pid: item.e.ClaudePid, Start: item.e.ClaudeStart}) {
				changed = append(changed, item)
			}
		}
		if len(changed) == 0 {
			return nil
		}
		err = save(fresh)
		if err == nil {
			p.logf("%s 已更新会话归属", w.dir)
			return nil
		}
		if !errors.Is(err, errConflict) || attempt >= 2 {
			return err
		}
		items = changed
	}
	return nil
}

func (p *patrol) wait(budget time.Duration) {
	deadline := time.Now().Add(budget)
	for len(p.pending) > 0 {
		final := time.Until(deadline) <= 0
		reg, errs, err := p.registrations()
		if err != nil {
			p.warn(err)
			return
		}
		p.bind(reg, errs, final)
		if len(p.pending) == 0 || final {
			return
		}
		time.Sleep(min(retryDelay, time.Until(deadline)))
	}
}

func (a app) run() error {
	if err := a.ensure(); err != nil {
		return err
	}
	lock, err := os.OpenFile(filepath.Join(a.data, "patrol.lock"), os.O_CREATE|os.O_RDWR, 0600)
	if err != nil {
		return err
	}
	defer lock.Close()
	if err = syscall.Flock(int(lock.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		return fmt.Errorf("无法取得巡检锁：%w", err)
	}
	roots, err := a.roots()
	if err != nil {
		return err
	}
	s, err := a.load()
	if err != nil {
		return err
	}
	now := time.Now()
	if info, err := os.Stat(a.log); err == nil && info.Size() >= 1<<20 {
		if err := os.Rename(a.log, a.log+".1"); err != nil {
			return err
		}
	}
	log, err := os.OpenFile(a.log, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0600)
	if err != nil {
		return err
	}
	defer log.Close()
	p := patrol{home: a.home, h: a.h, state: s, now: now, logf: func(format string, args ...any) {
		fmt.Fprintf(log, "%s %s\n", time.Now().Format("2006-01-02 15:04:05"), fmt.Sprintf(format, args...))
	}}
	workspaces, scanErr := scan(roots)
	if scanErr != nil {
		p.warn(scanErr)
	}
	seen := map[string]bool{}
	count := 0
	for _, w := range workspaces {
		seen[w.dir] = true
		count += len(w.tasks)
		p.workspace(w)
	}
	for dir, bucket := range s {
		if len(bucket) == 0 || !seen[dir] && scanErr == nil {
			delete(s, dir)
		}
	}
	p.wait(waitBudget)
	if err := writeJSON(a.stateFile, s); err != nil {
		return err
	}
	p.logf("巡检完成 工作区 %d 任务 %d 等待登记 %d 异常 %d", len(workspaces), count, len(p.pending), len(p.problems))
	if err := writeJSON(a.beat, map[string]int64{"ranAt": time.Now().Unix()}); err != nil {
		return err
	}
	return errors.Join(p.problems...)
}
