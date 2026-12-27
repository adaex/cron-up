package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"
)

func put(t *testing.T, path, data string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(data), 0600); err != nil {
		t.Fatal(err)
	}
}
func read(t *testing.T, path string) string {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}
func sample(t *testing.T, dir string) *workspace {
	t.Helper()
	w, err := readWorkspace(dir)
	if err != nil {
		t.Fatal(err)
	}
	return w
}

const baseTask = `{"id":"00000001","prompt":"task","cron":"30 12 * * *","recurring":true}`
const single = `{"tasks":[` + baseTask + `]}`

func TestScan(t *testing.T) {
	root := canonical(t.TempDir())
	for _, name := range []string{".", "a", "a/b/c", "node_modules/n", ".git/test", "a/b/c/d"} {
		put(t, filepath.Join(root, name, taskFile), single)
	}
	if err := os.Symlink(filepath.Join(root, "a"), filepath.Join(root, "link")); err != nil {
		t.Fatal(err)
	}
	work, err := scan([]string{root, root})
	if err != nil || len(work) != 3 {
		t.Fatal(len(work), err)
	}
}
func TestMaintenance(t *testing.T) {
	dir := canonical(t.TempDir())
	path := filepath.Join(dir, taskFile)
	put(t, path, `{"keep":1234567890123456789,"tasks":[`+baseTask+`,
 {"id":"beefbeef","extra":{"n":9007199254740999},"prompt":"b","cron":"1 1 * * *","recurring":true},
 {"id":"daffdaff","prompt":"c","cron":"0 0 1 1 *"},
 {"id":"d","prompt":"x","cron":"1 1 * * *","recurring":true},
 {"id":"d","prompt":"y","cron":"1 1 * * *","recurring":true},
 {"cron":"1 1 * * *","recurring":true},null]}`)
	w := sample(t, dir)
	reserved := map[string]bool{"00000002": true}
	if !w.needsIDs() || !w.maintain(reserved, t.Logf) {
		t.Fatal("maintenance skipped")
	}
	if err := w.save(); err != nil {
		t.Fatal(err)
	}
	w = sample(t, dir)
	if w.tasks[1].ID != "00000003" || w.tasks[2].ID != "daffdaff" || w.tasks[2].Permanent || w.tasks[3].invalid == "" || w.tasks[5].Permanent || w.tasks[6].invalid == "" {
		t.Fatal("invalid maintenance")
	}
	if w.maintain(reserved, t.Logf) {
		t.Fatal("not idempotent")
	}
	s := session{SessionID: "new", Pid: 42, Start: "stamp"}
	if !w.tasks[1].own(s) || w.tasks[1].own(s) {
		t.Fatal("claim is not idempotent")
	}
	if err := w.save(); err != nil {
		t.Fatal(err)
	}
	for _, part := range []string{"1234567890123456789", "9007199254740999", `"createdBySessionId": "new"`, `"createdByPid": 42`, `"createdByProcStart": "stamp"`} {
		if !strings.Contains(read(t, path), part) {
			t.Error("missing", part)
		}
	}
	put(t, path, single)
	if !errors.Is(w.save(), errConflict) || read(t, path) != single {
		t.Fatal("overwrote concurrent edit")
	}
}
func TestRefuseSymlinks(t *testing.T) {
	dir := t.TempDir()
	put(t, filepath.Join(dir, "real"), single)
	os.Mkdir(filepath.Join(dir, ".claude"), 0700)
	if err := os.Symlink(filepath.Join(dir, "real"), filepath.Join(dir, taskFile)); err != nil {
		t.Fatal(err)
	}
	if _, err := readWorkspace(dir); err == nil {
		t.Fatal("followed link")
	}
}
func TestConfiguration(t *testing.T) {
	dir := t.TempDir()
	if v, err := readModel(dir); err != nil || v != "" {
		t.Fatal(v, err)
	}
	for _, tc := range []struct {
		data, want string
		bad        bool
	}{
		{`{"model":"demo-1"}`, "demo-1", false}, {`{"executor":"claude","model":"demo-1"}`, "demo-1", false},
		{`{"executor":"codex"}`, "", true}, {`{"tasks":{}}`, "", true}, {`{"model":"$(date)"}`, "", true}, {`null`, "", true},
	} {
		put(t, filepath.Join(dir, ".claude/cron-up.json"), tc.data)
		v, err := readModel(dir)
		if (err != nil) != tc.bad || v != tc.want {
			t.Fatal(tc, v, err)
		}
	}
}
func TestReadOnly(t *testing.T) {
	a := newApp(canonical(t.TempDir()))
	path := filepath.Join(a.home, "space/demo", taskFile)
	put(t, path, single)
	for _, args := range [][]string{{"list"}, {"--help"}, {"version"}} {
		var out bytes.Buffer
		if err := a.cli(args, &out); err != nil || out.Len() == 0 {
			t.Fatal(err)
		}
	}
	if _, err := os.Stat(a.data); !os.IsNotExist(err) || read(t, path) != single {
		t.Fatal("read-only command wrote data")
	}
	if err := a.cli([]string{"logs", "task"}, &bytes.Buffer{}); err == nil {
		t.Fatal("unexpected keyword support")
	}
}
func TestRunLockAndInvalidState(t *testing.T) {
	a := newApp(t.TempDir())
	if err := a.ensure(); err != nil {
		t.Fatal(err)
	}
	f, err := os.Create(filepath.Join(a.data, "patrol.lock"))
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX); err != nil {
		t.Fatal(err)
	}
	if err := a.run(); err == nil {
		t.Fatal("overlapping run")
	}
	syscall.Flock(int(f.Fd()), syscall.LOCK_UN)
	put(t, a.stateFile, "null")
	if a.run() == nil || read(t, a.stateFile) != "null" {
		t.Fatal("invalid state lost")
	}
}
func TestQuietRun(t *testing.T) {
	a := newApp(canonical(t.TempDir()))
	a.h.path = filepath.Join(a.home, "missing-hc")
	dir := filepath.Join(a.home, "space", "demo")
	when := time.Now().Add(2 * time.Hour).Format("04 15")
	put(t, filepath.Join(dir, taskFile), strings.Replace(single, "30 12", when, 1))
	if err := a.run(); err != nil {
		t.Fatal(err)
	}
	w := sample(t, dir)
	if !w.tasks[0].Permanent {
		t.Fatal("not renewed")
	}
	var beat map[string]int64
	if json.Unmarshal([]byte(read(t, a.beat)), &beat) != nil || beat["ranAt"] == 0 {
		t.Fatal("no heartbeat")
	}
	put(t, a.stateFile, `{"/gone":{"x":{"pid":4,"herdr":"t1"}}}`)
	put(t, filepath.Join(dir, taskFile), `{"tasks":[]}`)
	if err := a.run(); err != nil || strings.TrimSpace(read(t, a.stateFile)) != "{}" {
		t.Fatal("failed to detach deleted tasks", err)
	}
}

func TestQuietPatrolPreservesUnchangedState(t *testing.T) {
	a := newApp(t.TempDir())
	if err := a.run(); err != nil {
		t.Fatal(err)
	}
	before, err := os.Stat(a.stateFile)
	if err != nil {
		t.Fatal(err)
	}
	if err := a.run(); err != nil {
		t.Fatal(err)
	}
	after, err := os.Stat(a.stateFile)
	if err != nil || !os.SameFile(before, after) {
		t.Fatal("replaced identical state", err)
	}
}
