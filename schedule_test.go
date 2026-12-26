package main

import (
	"testing"
	"time"
)

func instant(s string) time.Time {
	v, err := time.ParseInLocation("2006-01-02 15:04:05", s, time.Local)
	if err != nil {
		panic(err)
	}
	return v
}
func scheduleFor(expr string) *task {
	c, err := parse(expr)
	if err != nil {
		panic(err)
	}
	return &task{ID: "00000001", plan: c, Cron: expr}
}
func TestCalendar(t *testing.T) {
	for _, tc := range []struct{ expr, from, want string }{
		{"*/15 9-11 * * 1-5", "2026-12-25 11:45:00", "2026-12-28 09:00:00"},
		{"1,15,45 12 * * 7", "2026-12-26 09:00:00", "2026-12-27 12:01:00"},
		{"5/10 * * * 1-7", "2026-12-27 12:06:00", "2026-12-27 12:15:00"},
		{"0 10 28 * 0", "2026-12-26 11:00:00", "2026-12-27 10:00:00"},
		{"0 10 28 * 0", "2026-12-27 10:00:00", "2026-12-28 10:00:00"},
		{"0 0 29 2 *", "2096-02-29 00:00:00", "2104-02-29 00:00:00"},
	} {
		if v := scheduleFor(tc.expr).plan.next(instant(tc.from)); !v.Equal(instant(tc.want)) {
			t.Errorf("%s got %s want %s", tc.expr, v, tc.want)
		}
	}
	if !scheduleFor("0 0 30 2 *").plan.next(time.Now()).IsZero() {
		t.Fatal("invalid date")
	}
	for _, expr := range []string{"", "-1 * * * *", "*/0 * * * *", "* * * * 1-", "* * * 13 *", "60 * * * *", "*/99999999999999999999 * * * *", "1/2/3 * * * *", "0 0 * * * *"} {
		if _, err := parse(expr); err == nil {
			t.Errorf("accepted %s", expr)
		}
	}
}
func TestWindow(t *testing.T) {
	due := instant("2026-12-27 12:00:00")
	for _, tc := range []struct {
		task *task
		lead time.Duration
		want bool
	}{
		{scheduleFor("0 12 * * *"), lead, true},
		{scheduleFor("0 12 * * *"), lead + time.Millisecond, false},
		{scheduleFor("0 12 27 12 *"), lead + early, true},
		{scheduleFor("0 12 27 12 *"), lead + early + time.Millisecond, false},
		{scheduleFor("0 12 27 12 *"), -time.Hour, true},
		{scheduleFor("0 12 * * *"), -time.Minute, false},
	} {
		tc.task.CreatedAt = due.Add(-time.Hour).UnixMilli()
		if _, v := tc.task.window(due.Add(-tc.lead)); v != tc.want {
			t.Errorf("%s %s got %t", tc.task.Cron, tc.lead, v)
		}
	}
	slow := scheduleFor("0 12 * * *")
	slow.ID = "ffffffff"
	if slot, v := slow.window(due.Add(25 * time.Minute)); !v || !slot.Equal(due) {
		t.Error("missing delay")
	}
	slow.LastFiredAt = due.Add(time.Second).UnixMilli()
	if _, v := slow.window(due.Add(25 * time.Minute)); v {
		t.Fatal("already fired")
	}
	if smallID != 1629 {
		t.Errorf("unexpected threshold %d", smallID)
	}
}
func TestLifecycle(t *testing.T) {
	fired := instant("2026-12-27 12:00:01")
	for _, tc := range []struct {
		expr string
		age  time.Duration
		want bool
	}{
		{"0 12 * * *", time.Hour, false}, {"0 12 * * *", 24*time.Hour - lead, true},
		{"*/5 * * * *", time.Hour, false}, {"*/6 * * * *", time.Hour, false},
		{"*/10 * * * *", 4 * time.Minute, true}, {"0 12 27 12 *", 24 * time.Hour, false},
	} {
		task := scheduleFor(tc.expr)
		task.LastFiredAt = fired.UnixMilli()
		if got := task.rotate(fired.Unix()-5, fired.Add(tc.age)); got != tc.want {
			t.Errorf("%s got %v", tc.expr, got)
		}
		if task.rotate(fired.Unix()+10, fired.Add(tc.age)) {
			t.Fatal("new generation rotated twice")
		}
	}
}
func TestCooldown(t *testing.T) {
	now := time.Now()
	e := entry{}
	for i := 0; i < 3; i++ {
		e.fail(now)
		now = now.Add(interval)
	}
	if e.Fails != 3 || e.Cooldown != now.Add(cooldown-interval).Unix() {
		t.Fatal(e)
	}
	e.fail(now.Add(2 * cooldown))
	if e.Fails != 1 || e.Cooldown != 0 {
		t.Fatal(e)
	}
}
