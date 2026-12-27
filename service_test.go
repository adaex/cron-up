package main

import (
	"encoding/xml"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestServiceContract(t *testing.T) {
	home := filepath.Join(t.TempDir(), "a&b 'space'")
	a := newApp(home)
	roots, err := a.roots()
	if err != nil || len(roots) != 1 || roots[0] != filepath.Join(home, "space") {
		t.Fatal(roots, err)
	}
	put(t, a.config, `{"roots":["~/a","/b"],"keep":42}`)
	roots, err = a.roots()
	if err != nil || roots[0] != filepath.Join(home, "a") || roots[1] != "/b" {
		t.Fatal(roots, err)
	}
	raw := a.agent()
	if err := xml.Unmarshal(raw, new(any)); err != nil {
		t.Fatal(err)
	}
	for _, s := range []string{"local.cron-up", "a&amp;b", "cron-up-service", "<integer>300</integer>", "RunAtLoad"} {
		if !strings.Contains(string(raw), s) {
			t.Fatal(s)
		}
	}
	for _, bad := range []string{"null", "{}", "{", "{\"roots\":[\"relative\"]}"} {
		put(t, a.config, bad)
		if _, err := a.roots(); err == nil {
			t.Fatalf("unexpected config %s", bad)
		}
	}
}

func TestHomebrewLink(t *testing.T) {
	prefix := canonical(t.TempDir())
	exe := filepath.Join(prefix, "Cellar/cron-up/1.2.3/bin/cron-up")
	link := filepath.Join(prefix, "bin/cron-up")
	put(t, exe, "binary")
	if stablePath(exe) != exe {
		t.Fatal("used missing link")
	}
	if err := os.MkdirAll(filepath.Dir(link), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(exe, link); err != nil {
		t.Fatal(err)
	}
	if stablePath(exe) != link {
		t.Fatal("upgrade would leave a pinned path")
	}
}

func TestLaunchAgentIdentity(t *testing.T) {
	a := newApp(t.TempDir())
	status := "gui/501/local.cron-up = {\n\tprogram = " + a.script + "\n\trun interval = 300 seconds\n}"
	if !a.ownsAgent(status) {
		t.Fatal("missed exact path")
	}
	if a.ownsAgent(strings.Replace(status, a.script, a.script+"-alt", 1)) {
		t.Fatal("accepted a path with the same prefix")
	}
	if a.ownsAgent(strings.Replace(status, "program = ", "other = ", 1)) {
		t.Fatal("matched an argument instead of the executable")
	}
	want := a.agent()
	if strings.Contains(string(want), "StandardOutPath") {
		t.Fatal("unexpected stdout redirect in plist")
	}
	if a.sameAgent(status, want) {
		t.Fatal("matched missing plist")
	}
	put(t, a.plist, strings.Replace(string(want), "</dict>", "<key>StandardOutPath</key><string>/tmp/out</string></dict>", 1))
	if a.sameAgent(status, want) {
		t.Fatal("skipped stale plist update")
	}
	put(t, a.plist, string(want))
	if !a.sameAgent(status, want) {
		t.Fatal("reloaded identical plist")
	}
	if a.sameAgent(strings.Replace(status, "300", "600", 1), want) {
		t.Fatal("ignored interval mismatch")
	}
	if a.sameAgent(strings.Replace(status, "run interval = ", "other run interval = ", 1), want) {
		t.Fatal("matched substring interval line")
	}
	if a.sameAgent(strings.Replace(status, "}", "\tstdout path = /tmp/out\n}", 1), want) {
		t.Fatal("ignored stale stdout path in loaded agent")
	}
	if !a.sameAgent(strings.Replace(status, "}", "\tstderr path = "+a.errLog()+"\n}", 1), want) {
		t.Fatal("rejected matching stderr path in loaded agent")
	}
	if a.sameAgent(strings.Replace(status, "}", "\tstderr path = /tmp/err\n}", 1), want) {
		t.Fatal("ignored stale stderr path in loaded agent")
	}
}
