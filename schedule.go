package main

import (
	"fmt"
	"strconv"
	"strings"
	"time"
)

const (
	interval = 5 * time.Minute
	lead     = 6 * time.Minute
	early    = 90 * time.Second
	maxDelay = 30 * time.Minute
	// Keep the proportional delay below one minute even for a ten-year gap.
	smallID = uint64((1 << 32) * 2 / (3661 * 24 * 60))
)

type schedule struct {
	fields        [5]uint64
	either, dated bool
}

func number(s string) (int, error) {
	if s == "" || strings.Trim(s, "0123456789") != "" {
		return 0, fmt.Errorf("无效数字 %q", s)
	}
	n, err := strconv.ParseUint(s, 10, 31)
	return int(n), err
}

func parse(expr string) (schedule, error) {
	var c schedule
	p := strings.Fields(expr)
	if len(p) != 5 {
		return c, fmt.Errorf("需要五段 cron")
	}
	c.either = p[2] != "*" && p[4] != "*"
	c.dated = p[4] == "*"
	for i, b := range [5][2]int{{0, 59}, {0, 23}, {1, 31}, {1, 12}, {0, 7}} {
		if i < 4 && strings.Trim(p[i], "0123456789") != "" {
			c.dated = false
		}
		for part := range strings.SplitSeq(p[i], ",") {
			r, s, stepped := strings.Cut(part, "/")
			lo, hi, step := b[0], b[1], 1
			var err error
			if stepped {
				step, err = number(s)
				if err != nil || step == 0 {
					return c, fmt.Errorf("无效步长 %q", part)
				}
			}
			if r != "*" {
				start, end, span := strings.Cut(r, "-")
				lo, err = number(start)
				if err != nil {
					return c, err
				}
				if span {
					hi, err = number(end)
				} else if !stepped {
					hi = lo
				}
				if err != nil || lo < b[0] || lo > hi || hi > b[1] {
					return c, fmt.Errorf("无效范围 %q", part)
				}
			}
			for v := lo; v <= hi; v += step {
				c.fields[i] |= 1 << v
			}
		}
	}
	if c.fields[4]&(1<<7) != 0 {
		c.fields[4] |= 1
	}
	return c, nil
}

func (c schedule) has(i, n int) bool { return c.fields[i]&(1<<n) != 0 }
func (c schedule) day(t time.Time) bool {
	d, w := c.has(2, t.Day()), c.has(4, int(t.Weekday()))
	return c.has(3, int(t.Month())) && (d && w || c.either && (d || w))
}
func (c schedule) match(t time.Time) bool {
	return c.day(t) && c.has(1, t.Hour()) && c.has(0, t.Minute())
}

// Advance over nonmatching days in local time and traverse DST changes by instant.
func (c schedule) next(t time.Time) time.Time {
	end := t.AddDate(10, 0, 0)
	for v := t.Truncate(time.Minute).Add(time.Minute); v.Before(end); {
		switch {
		case !c.day(v):
			y, m, d := v.Date()
			next := time.Date(y, m, d+1, 0, 0, 0, 0, v.Location())
			if !next.After(v) {
				next = v.Add(time.Hour)
			}
			v = next
		case !c.has(1, v.Hour()):
			v = v.Add(time.Duration(60-v.Minute()) * time.Minute)
		case !c.has(0, v.Minute()):
			v = v.Add(time.Minute)
		default:
			return v
		}
	}
	return time.Time{}
}

func idNumber(id string) uint64 {
	if len(id) != 8 {
		return 1 << 32
	}
	n, err := strconv.ParseUint(id, 16, 32)
	if err != nil {
		return 1 << 32
	}
	return n
}

// Only Claude fires prompts. The slot is for display and deciding when to warm up.
func (t *task) window(now time.Time) (slot time.Time, want bool) {
	if t.invalid != "" {
		return
	}
	if t.once() {
		if t.CreatedAt > 0 {
			slot = t.plan.next(time.UnixMilli(t.CreatedAt).In(now.Location()).Add(-time.Minute))
		} else {
			slot = t.plan.next(now)
		}
		return slot, !slot.IsZero() && !slot.After(now.Add(lead+early))
	}
	slot = t.plan.next(now)
	for v := now.Truncate(time.Minute); now.Sub(v) <= maxDelay; v = v.Add(-time.Minute) {
		if !t.plan.match(v) {
			continue
		}
		delay := time.Duration(float64(slot.Sub(v)) * float64(idNumber(t.ID)) / (2 * (1 << 32)))
		if v.UnixMilli() > t.LastFiredAt && v.UnixMilli() >= t.CreatedAt && now.Sub(v) <= min(delay, maxDelay) {
			return v, true
		}
		break
	}
	return slot, !slot.IsZero() && !slot.After(now.Add(lead))
}

func (t *task) rotate(start int64, now time.Time) bool {
	if t.once() || start <= 0 || t.LastFiredAt <= start*1000 {
		return false
	}
	fired := time.UnixMilli(t.LastFiredAt).In(now.Location())
	next := t.plan.next(fired).Add(-lead)
	return next.After(fired) && !now.Before(next)
}
