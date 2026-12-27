package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"unicode/utf8"
)

const taskFile = ".claude/scheduled_tasks.json"

var errConflict = errors.New("任务已被其他进程更新，放弃本次写入")

type task struct {
	ID                                   string
	Cron                                 string
	Prompt                               string
	Recurring                            *bool
	Permanent                            bool
	CreatedAt, LastFiredAt               int64
	CreatedBySessionID                   string
	CreatedByPid                         int
	CreatedByProcStart, CreatedInProject string
	plan                                 schedule
	invalid                              string
	raw                                  json.RawMessage
}

func (t *task) once() bool {
	if t.Recurring != nil {
		return !*t.Recurring
	}
	return t.plan.dated
}
func (t *task) recurring() bool { return t.Recurring != nil && *t.Recurring }
func (t *task) patch(fields map[string]any) {
	var obj map[string]json.RawMessage
	if err := json.Unmarshal(t.raw, &obj); err != nil || obj == nil {
		return
	}
	for k, v := range fields {
		obj[k], _ = json.Marshal(v)
	}
	t.raw, _ = json.Marshal(obj)
}

// Reformatting and key order are immaterial. Compare raw values to preserve large numbers.
func (t *task) sameContent(other *task) bool {
	if bytes.Equal(t.raw, other.raw) {
		return true
	}
	var a, b map[string]json.RawMessage
	if json.Unmarshal(t.raw, &a) != nil || json.Unmarshal(other.raw, &b) != nil {
		return false
	}
	return maps.EqualFunc(a, b, func(a, b json.RawMessage) bool {
		var x, y bytes.Buffer
		return json.Compact(&x, a) == nil && json.Compact(&y, b) == nil && bytes.Equal(x.Bytes(), y.Bytes())
	})
}

func (t *task) own(s session) bool {
	if t.CreatedBySessionID == s.SessionID && t.CreatedByPid == s.Pid && t.CreatedByProcStart == s.Start {
		return false
	}
	t.patch(map[string]any{"createdBySessionId": s.SessionID, "createdByPid": s.Pid, "createdByProcStart": s.Start})
	t.CreatedBySessionID, t.CreatedByPid, t.CreatedByProcStart = s.SessionID, s.Pid, s.Start
	return true
}

type workspace struct {
	dir, model string
	configErr  error
	doc        map[string]json.RawMessage
	tasks      []*task
	original   []byte
}

var modelName = regexp.MustCompile("^[A-Za-z0-9][A-Za-z0-9_./:@+-]*$")

func readModel(dir string) (string, error) {
	data, err := regular(filepath.Join(dir, ".claude/cron-up.json"))
	if errors.Is(err, fs.ErrNotExist) {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	var obj map[string]json.RawMessage
	if json.Unmarshal(data, &obj) != nil || obj == nil {
		return "", errors.New("工作区配置需要 JSON 对象")
	}
	var model string
	for k, v := range obj {
		switch k {
		case "model":
			if json.Unmarshal(v, &model) != nil || !modelName.MatchString(model) {
				return "", errors.New("model 需要有效模型名")
			}
		case "executor":
			var name string
			if json.Unmarshal(v, &name) != nil || name != "claude" {
				return "", errors.New("工作区仅支持 Claude Code，请检查 .claude/cron-up.json 中的 executor 字段")
			}
		default:
			return "", fmt.Errorf("工作区不支持字段 %q", k)
		}
	}
	return model, nil
}

func regular(path string) ([]byte, error) {
	f, err := os.Lstat(path)
	if err != nil {
		return nil, err
	}
	if !f.Mode().IsRegular() {
		return nil, fmt.Errorf("%s 不是普通文件", path)
	}
	return os.ReadFile(path)
}
func readWorkspace(dir string) (*workspace, error) {
	w := &workspace{dir: dir}
	folder, err := os.Lstat(filepath.Join(dir, ".claude"))
	if err != nil {
		return nil, err
	}
	if !folder.IsDir() {
		return nil, fmt.Errorf("跳过非常规 .claude 目录")
	}
	w.original, err = regular(filepath.Join(dir, taskFile))
	if err != nil {
		return nil, err
	}
	if !utf8.Valid(w.original) || json.Unmarshal(w.original, &w.doc) != nil {
		return nil, errors.New("任务文件不是有效 JSON")
	}
	var entries []json.RawMessage
	if json.Unmarshal(w.doc["tasks"], &entries) != nil || entries == nil {
		return nil, errors.New("tasks 必须是数组")
	}
	w.model, w.configErr = readModel(dir)
	counts := map[string]int{}
	for _, raw := range entries {
		t := &task{raw: raw}
		err := json.Unmarshal(raw, t)
		counts[t.ID]++
		switch {
		case err != nil:
			t.invalid = "任务字段异常"
		case strings.TrimSpace(t.ID) == "" || strings.ContainsAny(t.ID, "\x00\r\n"):
			t.invalid = "任务 ID 无效"
		case strings.TrimSpace(t.Prompt) == "":
			t.invalid = "提示词为空"
		case t.CreatedInProject != "" && canonical(t.CreatedInProject) != dir:
			t.invalid = "所属工作区不匹配"
		default:
			if t.plan, err = parse(t.Cron); err != nil {
				t.invalid = "cron 无效"
			}
		}
		w.tasks = append(w.tasks, t)
	}
	for _, t := range w.tasks {
		if t.ID != "" && counts[t.ID] > 1 {
			t.invalid = "重复 ID"
		}
	}
	return w, nil
}
func (w *workspace) needsIDs() bool {
	for _, t := range w.tasks {
		if t.recurring() && t.invalid == "" && idNumber(t.ID) > smallID {
			return true
		}
	}
	return false
}

// Unrelated fields and malformed entries stay opaque across edits.
func (w *workspace) maintain(reserved map[string]bool, logf func(string, ...any)) bool {
	used := map[string]bool{}
	for _, t := range w.tasks {
		used[strings.ToLower(t.ID)] = true
	}
	changed := false
	n := 1
	for _, t := range w.tasks {
		if !t.recurring() || t.invalid != "" {
			continue
		}
		fields := map[string]any{}
		if !t.Permanent {
			t.Permanent = true
			fields["permanent"] = true
		}
		if reserved != nil && idNumber(t.ID) > smallID && !reserved[t.ID] {
			for uint64(n) <= smallID {
				id := fmt.Sprintf("%08x", n)
				n++
				if used[id] || reserved[id] {
					continue
				}
				logf("%s 周期任务 %s → %s", w.dir, t.ID, id)
				t.ID = id
				fields["id"] = id
				used[id] = true
				break
			}
		}
		if len(fields) > 0 {
			t.patch(fields)
			changed = true
		}
	}
	return changed
}

func (w *workspace) save() error {
	entries := make([]json.RawMessage, len(w.tasks))
	for i, t := range w.tasks {
		entries[i] = t.raw
	}
	w.doc["tasks"], _ = json.Marshal(entries)
	data, err := encode(w.doc)
	if err != nil {
		return err
	}
	path := filepath.Join(w.dir, taskFile)
	st, err := os.Lstat(path)
	if err != nil {
		return err
	}
	err = atomic(path, data, st.Mode().Perm(), func() error {
		current, err := regular(path)
		if err != nil {
			return err
		}
		if !bytes.Equal(w.original, current) {
			return errConflict
		}
		return nil
	})
	if err == nil {
		w.original = data
	}
	return err
}

func encode(v any) ([]byte, error) {
	var buf bytes.Buffer
	e := json.NewEncoder(&buf)
	e.SetIndent("", "  ")
	e.SetEscapeHTML(false)
	err := e.Encode(v)
	return buf.Bytes(), err
}
func atomic(path string, data []byte, mode fs.FileMode, check func() error) error {
	f, err := os.CreateTemp(filepath.Dir(path), ".cron-up-*")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	if _, err = f.Write(data); err == nil {
		err = f.Chmod(mode)
	}
	if closeErr := f.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		return err
	}
	if check != nil {
		if err := check(); err != nil {
			return err
		}
	}
	return os.Rename(f.Name(), path)
}
func writeJSON(path string, v any) error {
	data, err := encode(v)
	if err != nil {
		return err
	}
	if info, err := os.Lstat(path); err == nil && info.Mode().IsRegular() && info.Mode().Perm() == 0600 && info.Size() == int64(len(data)) {
		if old, err := os.ReadFile(path); err == nil && bytes.Equal(old, data) {
			return nil
		}
	}
	return atomic(path, data, 0600, nil)
}
func canonical(p string) string {
	if v, err := filepath.EvalSymlinks(p); err == nil {
		return v
	}
	return filepath.Clean(p)
}

func scan(roots []string) ([]*workspace, error) {
	var result []*workspace
	var problems []error
	seen := map[string]int{}
	var visit func(string, int)
	visit = func(dir string, depth int) {
		if d, ok := seen[dir]; ok && d <= depth {
			return
		}
		_, visited := seen[dir]
		seen[dir] = depth
		if !visited {
			w, err := readWorkspace(dir)
			if err == nil {
				if len(w.tasks) > 0 {
					result = append(result, w)
				}
			} else if !errors.Is(err, fs.ErrNotExist) {
				problems = append(problems, fmt.Errorf("%s：%w", dir, err))
			}
		}
		if depth == 3 {
			return
		}
		entries, err := os.ReadDir(dir)
		if err != nil && !errors.Is(err, fs.ErrNotExist) {
			problems = append(problems, err)
		}
		for _, e := range entries {
			if !e.IsDir() || strings.HasPrefix(e.Name(), ".") || slices.Contains([]string{"node_modules", "Library", "Applications", "Movies", "Downloads", "Documents", "Desktop", "Pictures", "Music", "Public"}, e.Name()) {
				continue
			}
			visit(filepath.Join(dir, e.Name()), depth+1)
		}
	}
	for _, root := range roots {
		visit(canonical(root), 0)
	}
	return result, errors.Join(problems...)
}
