package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"
)

// This executable is also the isolated "claude" child in the process-tree test.
func TestLocalClient(t *testing.T) {
	if os.Getenv("CRON_UP_TEST_CHILD") == "1" {
		time.Sleep(20 * time.Second)
	}
}

func mock(t *testing.T) (app, *workspace, *patrol) {
	t.Helper()
	a := newApp(canonical(t.TempDir()))
	dir := filepath.Join(a.home, "space/demo")
	put(t, filepath.Join(dir, taskFile), strings.Replace(single, `"recurring":true`, `"recurring":true,"permanent":true,"createdBySessionId":"original"`, 1))
	put(t, filepath.Join(dir, ".claude/cron-up.json"), `{"model":"demo-1"}`)
	a.h.path = filepath.Join(a.home, "hc")
	t.Setenv("MOCK_HC", a.home)
	put(t, a.h.path, `#!/bin/sh
set -eu
cd "$MOCK_HC"
printf '%s\n' "$*" >> calls
case $1 in
 ls)
   case "$4" in
     cron-up-anchor=1) printf '{"terminals":[{"address":"t9"}]}' ;;
     *) cat list ;;
   esac ;;
 get) cat "$3" ;;
 run) printf '{"address":"t1"}' ;;
 send) printf '%s' "$3" > line ;;
 label) : ;;
 kill) printf '{"state":"finished"}' ;;
 *) exit 1 ;;
esac
`)
	if err := os.Chmod(a.h.path, 0700); err != nil {
		t.Fatal(err)
	}
	put(t, filepath.Join(a.home, "list"), `{"terminals":[]}`)
	put(t, filepath.Join(a.home, "t9"), fmt.Sprintf(`{"address":"t9","state":"live","pid":%d,"labels":{"herdr.space":"cron-tasks","herdr.tab":"cron-tasks-anchor","cron-up-anchor":"1"},"cwd":"/tmp/cron-tasks"}`, os.Getpid()))
	now := instant("2026-12-27 12:25:00")
	put(t, filepath.Join(a.home, "t1"), fmt.Sprintf(`{"address":"t1","state":"live","pid":%d,"cwd":%q,"created_ms":%d,"labels":{"herdr.space":"cron-tasks","cron-up":"00000001"},"status":{"state":"idle","app":"claude-code"}}`, os.Getpid(), dir, now.UnixMilli()))
	p := &patrol{home: a.home, h: a.h, state: state{}, now: now, logf: t.Logf}
	return a, sample(t, dir), p
}

func TestShellArguments(t *testing.T) {
	if launchLine("", "") != "claude" {
		t.Fatal("default route changed")
	}
	title := "user's task $(echo unsafe) $HOME !"
	cmd := exec.Command("/bin/sh", "-c", "claude(){ printf '%s\\n' \"$@\"; }; "+launchLine("demo-1", title+"\nbody"))
	out, err := cmd.Output()
	if err != nil || string(out) != "--model\ndemo-1\n--name\n"+title+"\n" {
		t.Fatal(string(out), err)
	}
}

func TestStartRegisterAndHandOff(t *testing.T) {
	a, w, p := mock(t)
	p.workspace(w)
	if len(p.pending) != 1 || len(p.problems) > 0 {
		t.Fatal(p.problems)
	}
	if line := read(t, filepath.Join(a.home, "line")); line != "claude --model 'demo-1' --name 'task'" {
		t.Fatal(line)
	}
	if !strings.Contains(read(t, filepath.Join(a.home, "calls")), "--no-parent") {
		t.Fatal("parent lifetime inherited")
	}
	p.wait(0)
	if p.pending[0].e.Fails != 0 || sample(t, w.dir).tasks[0].CreatedBySessionID != "original" {
		t.Fatal("premature claim")
	}
	binary, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	client := filepath.Join(a.home, "claude")
	data, err := os.ReadFile(binary)
	if err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(client, data, 0700); err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(client, "-test.run=^TestLocalClient$")
	cmd.Env = append(os.Environ(), "CRON_UP_TEST_CHILD=1")
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() { cmd.Process.Kill(); cmd.Wait() }()
	pid := cmd.Process.Pid
	stamp, err := fingerprint(pid)
	if err != nil {
		t.Fatal(err)
	}
	put(t, filepath.Join(a.home, ".claude/sessions", strconv.Itoa(pid)+".json"), fmt.Sprintf(`{"pid":%d,"sessionId":"new","cwd":%q,"procStart":%q,"kind":"interactive"}`, pid, w.dir, stamp))
	p.wait(0)
	if len(p.pending) != 0 || len(p.problems) > 0 {
		t.Fatal("registration failed", p.problems)
	}
	task := sample(t, w.dir).tasks[0]
	if task.CreatedBySessionID != "new" || task.CreatedByPid != pid || task.CreatedByProcStart != stamp {
		t.Fatal(task)
	}
	p.workspace(sample(t, w.dir))
	calls := read(t, filepath.Join(a.home, "calls"))
	if strings.Count(calls, "run --json") != 1 || strings.Contains(calls, "kill") {
		t.Fatal(calls)
	}
}

func TestAdoptOrProtect(t *testing.T) {
	for _, tc := range []struct {
		name  string
		count int
		err   bool
	}{{"adopt", 1, false}, {"ambiguous", 2, true}, {"broken list", 0, true}} {
		t.Run(tc.name, func(t *testing.T) {
			a, w, p := mock(t)
			var terms []summary
			for i := 0; i < tc.count; i++ {
				terms = append(terms, summary{Address: "t1", Cwd: w.dir, State: "live", Status: "idle"})
			}
			b, _ := json.Marshal(map[string]any{"terminals": terms})
			put(t, filepath.Join(a.home, "list"), string(b))
			p.workspace(w)
			if (len(p.problems) > 0) != tc.err {
				t.Fatal(p.problems)
			}
			if !tc.err && (len(p.pending) != 1 || p.pending[0].e.Address != "t1") {
				t.Fatal("not adopted")
			}
			if strings.Contains(read(t, filepath.Join(a.home, "calls")), "run --json") {
				t.Fatal("duplicate launch")
			}
		})
	}
}

func TestRotation(t *testing.T) {
	for _, tc := range []struct {
		status string
		rotate bool
	}{{"working", false}, {"", false}, {"new-state", false}, {"idle", true}, {"blocked", true}, {"done", true}} {
		t.Run(tc.status, func(t *testing.T) {
			a, w, p := mock(t)
			path := filepath.Join(a.home, "t1")
			pid := os.Getppid()
			cliStamp, err := fingerprint(pid)
			if err != nil {
				t.Fatal(err)
			}
			put(t, filepath.Join(a.home, ".claude/sessions", strconv.Itoa(pid)+".json"), fmt.Sprintf(`{"pid":%d,"kind":"interactive","cwd":%q,"sessionId":"original","procStart":%q}`, pid, w.dir, cliStamp))
			term := strings.Replace(read(t, path), "idle", tc.status, 1)
			put(t, path, strings.Replace(term, `"status":`, fmt.Sprintf(`"foreground":{"pid":%d,"name":"claude"},"status":`, pid), 1))
			v := w.tasks[0]
			v.LastFiredAt = p.now.Add(-24*time.Hour + 5*time.Minute).UnixMilli()
			stamp, _ := fingerprint(os.Getpid())
			e := &entry{Pid: os.Getpid(), SessionID: "original", Address: "t1", ClaudePid: pid, ClaudeStart: cliStamp, Start: stamp, Started: p.now.Add(-24 * time.Hour).Unix()}
			if err := p.prepare(w, v, e); err != nil {
				t.Fatal(err)
			}
			calls := read(t, filepath.Join(a.home, "calls"))
			if strings.Contains(calls, "kill --json") != tc.rotate || strings.Contains(calls, "run --json") != tc.rotate {
				t.Fatal(calls)
			}
		})
	}
}

func TestBlockedStartupAndReusedPID(t *testing.T) {
	a, w, p := mock(t)
	path := filepath.Join(a.home, "t1")
	put(t, path, strings.Replace(read(t, path), "idle", "blocked", 1))
	p.workspace(w)
	e := p.pending[0].e
	p.now = p.now.Add(grace)
	e.Start = "other"
	p.bind(map[int][]session{os.Getpid(): nil}, nil, true)
	if strings.Contains(read(t, filepath.Join(a.home, "calls")), "kill") {
		t.Fatal("killed another process")
	}
	e.Start, _ = fingerprint(os.Getpid())
	p.pending = []pending{{w, w.tasks[0], e}}
	p.bind(map[int][]session{os.Getpid(): nil}, nil, true)
	if e.Fails != 1 || e.Pid != 0 {
		t.Fatal("stalled launch was not retired", e)
	}
}

func TestConcurrentUpdateWhileRegistering(t *testing.T) {
	for _, tc := range []struct {
		name  string
		edit  func(string) string
		claim bool
	}{
		{"other task inserted", func(s string) string {
			return strings.Replace(s, "[", `[{"id":"00000002","prompt":"new","cron":"0 0 * * *","lastFiredAt":12345},`, 1)
		}, true},
		{"task replaced", func(s string) string { return strings.Replace(s, `"prompt":"task"`, `"prompt":"changed"`, 1) }, false},
		{"task just fired", func(s string) string {
			return strings.Replace(s, `"prompt":"task"`, `"prompt":"task","lastFiredAt":12345`, 1)
		}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			a, w, p := mock(t)
			p.workspace(w)
			path := filepath.Join(w.dir, taskFile)
			edited := tc.edit(read(t, path))
			put(t, path, edited)
			root := os.Getpid()
			p.bind(map[int][]session{root: {{Pid: os.Getppid(), Cwd: w.dir, Start: "timestamp", SessionID: "dedicated"}}}, nil, true)
			after := read(t, path)
			if !tc.claim {
				if after != edited || len(p.problems) == 0 {
					t.Fatalf("conflicting edit lost or not reported: %s", after)
				}
				return
			}
			tasks := sample(t, w.dir).tasks
			if len(tasks) != 2 || tasks[0].LastFiredAt != 12345 || tasks[1].CreatedBySessionID != "dedicated" || len(p.problems) != 0 {
				t.Fatalf("failed to merge unrelated change: %s %v", after, p.problems)
			}
			if strings.Count(read(t, filepath.Join(a.home, "calls")), "run --json") != 1 {
				t.Fatal("relaunched")
			}
		})
	}
}

func TestShellAfterClaudeExit(t *testing.T) {
	a, w, p := mock(t)
	stamp, _ := fingerprint(os.Getpid())
	e := &entry{Pid: os.Getpid(), Address: "t0", Start: stamp, Started: p.now.Add(-24 * time.Hour).Unix(), SessionID: "previous", ClaudePid: 2147483647, ClaudeStart: "ended"}
	put(t, filepath.Join(a.home, "t0"), fmt.Sprintf(`{"address":"t0","state":"live","pid":%d,"cwd":%q,"labels":{"herdr.space":"cron-tasks","cron-up":"00000001"},"foreground":{"name":"zsh","pid":%d}}`, os.Getpid(), w.dir, os.Getpid()))
	if err := p.prepare(w, w.tasks[0], e); err != nil {
		t.Fatal(err)
	}
	calls := read(t, filepath.Join(a.home, "calls"))
	if strings.Contains(calls, "kill") || !strings.Contains(calls, "label t0 cron-up=") || e.Address != "t1" || len(p.pending) != 1 {
		t.Fatal(calls, e)
	}
}

func TestUserTookOverTerminal(t *testing.T) {
	t.Run("replacement conversation detaches and opens fresh terminal", func(t *testing.T) {
		a, w, p := mock(t)
		stamp, _ := fingerprint(os.Getpid())
		e := &entry{Pid: os.Getpid(), Address: "t0", Start: stamp, Started: p.now.Add(-24 * time.Hour).Unix(), SessionID: "original", ClaudePid: os.Getppid(), ClaudeStart: "old"}
		put(t, filepath.Join(a.home, "t0"), fmt.Sprintf(`{"address":"t0","state":"live","pid":%d,"cwd":%q,"labels":{"herdr.space":"cron-tasks","cron-up":"00000001"},"foreground":{"name":"claude","pid":12345},"status":{"state":"idle","app":"claude-code"}}`, os.Getpid(), w.dir))
		w.tasks[0].LastFiredAt = p.now.Add(-24*time.Hour + 5*time.Minute).UnixMilli()
		if err := p.prepare(w, w.tasks[0], e); err != nil {
			t.Fatal(err)
		}
		calls := read(t, filepath.Join(a.home, "calls"))
		if strings.Contains(calls, "kill") || !strings.Contains(calls, "label t0 cron-up=") || e.Address != "t1" || len(p.pending) != 1 {
			t.Fatal("failed to preserve replacement session and warm new terminal", calls, e)
		}
	})
	t.Run("switched session in same process detaches and opens fresh terminal", func(t *testing.T) {
		a, w, p := mock(t)
		pid := os.Getppid()
		stamp, _ := fingerprint(os.Getpid())
		cliStamp, _ := fingerprint(pid)
		e := &entry{Pid: os.Getpid(), Address: "t0", Start: stamp, Started: p.now.Add(-24 * time.Hour).Unix(), SessionID: "task", ClaudePid: pid, ClaudeStart: cliStamp}
		put(t, filepath.Join(a.home, "t0"), fmt.Sprintf(`{"address":"t0","state":"live","pid":%d,"cwd":%q,"labels":{"herdr.space":"cron-tasks","cron-up":"00000001"},"foreground":{"name":"claude","pid":%d},"status":{"state":"idle","app":"claude-code"}}`, os.Getpid(), w.dir, pid))
		put(t, filepath.Join(a.home, ".claude/sessions", strconv.Itoa(pid)+".json"), fmt.Sprintf(`{"pid":%d,"kind":"interactive","cwd":%q,"sessionId":"personal","procStart":%q}`, pid, w.dir, cliStamp))
		w.tasks[0].LastFiredAt = p.now.Add(-24*time.Hour + 5*time.Minute).UnixMilli()
		if err := p.prepare(w, w.tasks[0], e); err != nil {
			t.Fatal(err)
		}
		calls := read(t, filepath.Join(a.home, "calls"))
		if strings.Contains(calls, "kill") || !strings.Contains(calls, "label t0 cron-up=") || e.Address != "t1" || len(p.pending) != 1 {
			t.Fatal("failed to detach switched conversation", calls, e)
		}
	})
	t.Run("original session with changed foreground stays untouched", func(t *testing.T) {
		a, w, p := mock(t)
		pid := os.Getppid()
		stamp, _ := fingerprint(os.Getpid())
		cliStamp, _ := fingerprint(pid)
		e := &entry{Pid: os.Getpid(), Address: "t1", Start: stamp, Started: p.now.Add(-24 * time.Hour).Unix(), SessionID: "original", ClaudePid: pid, ClaudeStart: cliStamp}
		path := filepath.Join(a.home, "t1")
		put(t, path, strings.Replace(read(t, path), `"status":`, `"foreground":{"name":"vim","pid":12345},"status":`, 1))
		put(t, filepath.Join(a.home, ".claude/sessions", strconv.Itoa(pid)+".json"), fmt.Sprintf(`{"pid":%d,"kind":"interactive","cwd":%q,"sessionId":"original","procStart":%q}`, pid, w.dir, cliStamp))
		w.tasks[0].LastFiredAt = p.now.Add(-24*time.Hour + 5*time.Minute).UnixMilli()
		if err := p.prepare(w, w.tasks[0], e); err == nil {
			t.Fatal("expected foreground mismatch protection")
		}
		calls := read(t, filepath.Join(a.home, "calls"))
		if strings.Contains(calls, "kill") || strings.Contains(calls, "run --json") || strings.Contains(calls, "label ") {
			t.Fatal("changed original session", calls)
		}
	})
}

func TestSessionIDChangedWithinSameClaudeProcess(t *testing.T) {
	a, w, p := mock(t)
	pid := os.Getppid()
	stamp, err := fingerprint(os.Getpid())
	if err != nil {
		t.Fatal(err)
	}
	start, err := fingerprint(pid)
	if err != nil {
		t.Fatal(err)
	}
	e := &entry{Pid: os.Getpid(), Address: "t1", Start: stamp, SessionID: "task", ClaudePid: pid, ClaudeStart: start}
	path := filepath.Join(a.home, "t1")
	put(t, path, strings.Replace(read(t, path), `"status":`, fmt.Sprintf(`"foreground":{"name":"claude","pid":%d},"status":`, pid), 1))
	put(t, filepath.Join(a.home, ".claude/sessions", strconv.Itoa(pid)+".json"), fmt.Sprintf(`{"pid":%d,"kind":"interactive","cwd":%q,"sessionId":"personal","procStart":%q}`, pid, w.dir, start))
	if p.stop(e, w.dir, w.tasks[0].ID, false) == nil || strings.Contains(read(t, filepath.Join(a.home, "calls")), "kill") {
		t.Fatal("closed another conversation")
	}
}

func TestSendFailureStaysInRegistrationQueue(t *testing.T) {
	a, w, p := mock(t)
	put(t, a.h.path, strings.Replace(read(t, a.h.path), "> line ;;", "> line; exit 1 ;;", 1))
	p.workspace(w)
	if len(p.pending) != 1 || len(p.problems) == 0 {
		t.Fatalf("lost a possibly successful start: %v", p.problems)
	}
	if strings.Count(read(t, filepath.Join(a.home, "calls")), "run --json") != 1 {
		t.Fatal("duplicate terminal")
	}
}

func TestForegroundChangedWhileRegistering(t *testing.T) {
	a, w, p := mock(t)
	p.workspace(w)
	path := filepath.Join(a.home, "t1")
	put(t, path, strings.Replace(read(t, path), `"status":`, `"foreground":{"pid":321,"name":"claude"},"status":`, 1))
	reg := map[int][]session{os.Getpid(): {{Pid: 123, SessionID: "background", Cwd: w.dir, Start: "stamp"}}}
	p.bind(reg, nil, false)
	if len(p.pending) != 1 || len(p.problems) != 0 {
		t.Fatalf("dropped transient foreground mismatch before final pass: pending=%d problems=%v", len(p.pending), p.problems)
	}
	p.bind(reg, nil, true)
	if len(p.problems) == 0 || sample(t, w.dir).tasks[0].CreatedBySessionID != "original" {
		t.Fatal("handed a task to a background conversation")
	}
}

func TestTransientRegistryErrorRetriesThenSucceeds(t *testing.T) {
	_, w, p := mock(t)
	p.workspace(w)
	root := os.Getpid()
	p.bind(map[int][]session{}, map[int]error{root: errors.New("partial write")}, false)
	if len(p.pending) != 1 || len(p.problems) != 0 {
		t.Fatalf("did not retry transient registry error: pending=%d problems=%v", len(p.pending), p.problems)
	}
	p.bind(map[int][]session{root: {{Pid: os.Getppid(), SessionID: "ready", Cwd: w.dir, Start: "stamp"}}}, nil, false)
	if len(p.pending) != 0 || len(p.problems) != 0 || sample(t, w.dir).tasks[0].CreatedBySessionID != "ready" {
		t.Fatalf("retry did not claim task: pending=%d problems=%v", len(p.pending), p.problems)
	}

	_, w2, p2 := mock(t)
	p2.workspace(w2)
	p2.bind(map[int][]session{}, map[int]error{root: errors.New("corrupt")}, true)
	if len(p2.pending) != 0 || len(p2.problems) != 1 || !strings.Contains(p2.problems[0].Error(), "t1") {
		t.Fatalf("did not report persistent registry error on final pass: pending=%d problems=%v", len(p2.pending), p2.problems)
	}
}

func TestAssignConflictRetriesOnlyChangedItems(t *testing.T) {
	a, _, p := mock(t)
	dir := filepath.Join(a.home, "space/demo")
	path := filepath.Join(dir, taskFile)
	put(t, path, `{"tasks":[`+
		`{"id":"00000001","prompt":"first","cron":"30 12 * * *","recurring":true,"permanent":true,"createdBySessionId":"original"},`+
		`{"id":"00000002","prompt":"second","cron":"30 12 * * *","recurring":true,"permanent":true,"createdBySessionId":"original"}]}`)
	stamp, _ := fingerprint(os.Getpid())
	put(t, filepath.Join(a.home, "t2"), fmt.Sprintf(`{"address":"t2","state":"live","pid":%d,"cwd":%q,"created_ms":%d,"labels":{"herdr.space":"cron-tasks","cron-up":"00000002"},"status":{"state":"idle","app":"claude-code"}}`, os.Getpid(), dir, p.now.UnixMilli()))
	w := sample(t, dir)
	e1 := &entry{Pid: os.Getpid(), Address: "t1", Start: stamp, Started: p.now.Unix()}
	e2 := &entry{Pid: os.Getpid(), Address: "t2", Start: stamp, Started: p.now.Unix()}
	p.pending = []pending{{w, w.tasks[0], e1}, {w, w.tasks[1], e2}}
	put(t, path, strings.Replace(read(t, path), `"prompt":"first"`, `"prompt":"edited"`, 1))

	conflicts := 1
	p.save = func(fresh *workspace) error {
		if conflicts > 0 {
			conflicts--
			put(t, path, strings.Replace(read(t, path), "[", `[{"id":"00000003","prompt":"concurrent","cron":"0 0 * * *","lastFiredAt":999},`, 1))
		}
		return fresh.save()
	}
	reg := map[int][]session{os.Getpid(): {{Pid: os.Getppid(), SessionID: "ready", Cwd: dir, Start: "stamp"}}}
	// Even on the final pass, transient save conflicts retry inside assign without duplicate warnings.
	p.bind(reg, nil, true)
	if len(p.pending) != 0 || len(p.problems) != 1 {
		t.Fatalf("retry did not settle cleanly without duplicate warnings: pending=%d problems=%v", len(p.pending), p.problems)
	}
	tasks := sample(t, dir).tasks
	if len(tasks) != 3 || tasks[0].ID != "00000003" || tasks[1].CreatedBySessionID != "original" || tasks[2].CreatedBySessionID != "ready" {
		t.Fatalf("unexpected tasks after conflict retry: %+v", tasks)
	}

	// Persistent save conflicts eventually report errConflict.
	_, w2, p2 := mock(t)
	p2.workspace(w2)
	path2 := filepath.Join(w2.dir, taskFile)
	attempts := 0
	p2.save = func(fresh *workspace) error {
		attempts++
		put(t, path2, strings.Replace(read(t, path2), "[", fmt.Sprintf(`[{"id":"0000000%d","prompt":"concurrent","cron":"0 0 * * *"},`, attempts+2), 1))
		return fresh.save()
	}
	p2.bind(map[int][]session{os.Getpid(): {{Pid: os.Getppid(), SessionID: "ready", Cwd: w2.dir, Start: "stamp"}}}, nil, true)
	if len(p2.pending) != 0 || attempts != 3 || len(p2.problems) != 1 || !errors.Is(p2.problems[0], errConflict) {
		t.Fatalf("persistent conflict did not report errConflict: attempts=%d pending=%d problems=%v", attempts, len(p2.pending), p2.problems)
	}
}

func TestMissingRegistryDoesNotRetireAnIdleConversation(t *testing.T) {
	for _, status := range []string{"idle", "done"} {
		t.Run(status, func(t *testing.T) {
			a, w, p := mock(t)
			p.workspace(w)
			path := filepath.Join(a.home, "t1")
			put(t, path, strings.Replace(read(t, path), "idle", status, 1))
			p.now = p.now.Add(grace)
			p.bind(map[int][]session{os.Getpid(): nil}, nil, true)
			if strings.Contains(read(t, filepath.Join(a.home, "calls")), "kill") {
				t.Fatal("closed a conversation without identity evidence")
			}
		})
	}
}
