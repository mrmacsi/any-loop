// Package poll is the coder's poll loop: decide whether anything needs the
// agent (unread message, startable task, periodic self-anchor, @close), and
// otherwise wait on the tiered cadence, waking early when the channel changes.
package poll

import (
	"crypto/sha256"
	"os"
	"strconv"
	"time"

	"github.com/mrmacsi/any-loop/internal/channel"
	"github.com/mrmacsi/any-loop/internal/jsonx"
	"github.com/mrmacsi/any-loop/internal/questions"
	"github.com/mrmacsi/any-loop/internal/tasks"
)

// Cadence: 30 s per cycle for the first 20 cycles, then 60 s, up to 100.
const (
	Tier1Cycles = 20
	Tier1       = 30 * time.Second
	Tier2       = 60 * time.Second
	MaxCycles   = 100
)

// Service runs poll cycles against one channel.
type Service struct {
	Store channel.Store
	// RemindEvery is the coder self-anchor interval.
	RemindEvery time.Duration
	// Anchor is the self-anchor text.
	Anchor func() string
	// StopBackground kills the daemons when an @close is honoured.
	StopBackground func() bool
	// WakeSlice is how often a wait checks the channel for changes.
	WakeSlice time.Duration
	// Tier1Wait and Tier2Wait override the cadence (tests).
	Tier1Wait, Tier2Wait time.Duration
}

// Result is a poll outcome: the JSON payload and the exit code (0 act now,
// 2 nothing, 3 idle cap, 4 close now).
type Result struct {
	Payload *jsonx.Object
	Code    int
}

func (s Service) waitFor(cycle int) time.Duration {
	if cycle <= Tier1Cycles {
		if s.Tier1Wait > 0 {
			return s.Tier1Wait
		}
		return Tier1
	}
	if s.Tier2Wait > 0 {
		return s.Tier2Wait
	}
	return Tier2
}

// nextWaitMs is reported to callers in milliseconds, always the real cadence.
func nextWaitMs(cycle int) int {
	if cycle <= Tier1Cycles {
		return int(Tier1 / time.Millisecond)
	}
	return int(Tier2 / time.Millisecond)
}

// Run blocks until something is actionable, the idle cap, or close now.
func (s Service) Run(maxCycles int, heartbeat bool) Result {
	for cycle := 1; cycle <= maxCycles; cycle++ {
		doc, err := s.Store.Read()
		if err != nil {
			time.Sleep(s.slice()) // mid-edit: retry without burning a cycle
			cycle--
			continue
		}
		if actionable(doc) {
			return s.result(base(channel.Unread(doc), pendingTasks(doc), cycle, false), 0)
		}
		pending := pendingTasks(doc)
		if r, ok := s.closeIfReady(cycle); ok {
			return r
		}
		if heartbeat {
			s.heartbeat()
		}
		if doc, err := s.Store.Read(); err == nil && s.SelfRemindDue(doc) {
			s.MarkSelfReminded()
			p := base(nil, pending, cycle, false).Set("self_remind", true).Set("self_remind_anchor", s.Anchor())
			return s.result(p, 0)
		}
		// Take the baseline first, then look again: a message that landed
		// after the check above (and before the baseline) would otherwise
		// sleep through a whole wait.
		baseline := s.fingerprint()
		if doc, err := s.Store.Read(); err == nil && actionable(doc) {
			cycle--
			continue
		}
		s.waitWithWake(s.waitFor(cycle), baseline)
	}

	s.MarkSelfReminded()
	var pending []any
	if doc, err := s.Store.Read(); err == nil {
		pending = pendingTasks(doc)
	}
	p := base(nil, pending, maxCycles, true).Set("self_remind", true).Set("self_remind_anchor", s.Anchor())
	return s.result(p, 3)
}

// actionable reports unread messages, or pending tasks while idle.
func actionable(doc *jsonx.Object) bool {
	return len(channel.Unread(doc)) > 0 || (len(pendingTasks(doc)) > 0 && doc.String("status") == "idle")
}

// Once runs a single cycle and returns at once.
func (s Service) Once(cycle, maxCycles int, heartbeat bool) Result {
	doc, err := s.Store.Read()
	if err != nil {
		p := jsonx.NewObject().
			Set("ok", false).
			Set("error", "channel missing or unparseable (user may be mid-edit)").
			Set("has_unread", false).
			Set("unread_count", 0).
			Set("messages", []any{}).
			Set("cycle", cycle).
			Set("next_wait_ms", int(Tier1/time.Millisecond)).
			Set("idle_capped", false)
		return s.result(p, 2)
	}
	unread := channel.Unread(doc)
	if len(unread) == 0 && heartbeat {
		s.heartbeat()
	}

	selfRemind := false
	if doc, err := s.Store.Read(); err == nil && s.SelfRemindDue(doc) {
		selfRemind = true
		s.MarkSelfReminded()
	}

	idleCapped := cycle >= maxCycles
	var pending []any
	status := ""
	if doc, err := s.Store.Read(); err == nil {
		pending = pendingTasks(doc)
		status = doc.String("status")
	}
	actionable := len(unread) > 0 || (len(pending) > 0 && status == "idle") || selfRemind
	if !actionable {
		if r, ok := s.closeIfReady(cycle); ok {
			return r
		}
	}

	p := base(unread, pending, cycle, idleCapped).Set("self_remind", selfRemind)
	if selfRemind {
		p.Set("self_remind_anchor", s.Anchor())
	}
	code := 2
	switch {
	case actionable:
		code = 0
	case idleCapped:
		code = 3
	}
	return s.result(p, code)
}

func base(unread []channel.Message, pending []any, cycle int, idleCapped bool) *jsonx.Object {
	msgs := make([]any, len(unread))
	for i, m := range unread {
		msgs[i] = m
	}
	ids := make([]any, len(pending))
	for i, p := range pending {
		ids[i] = p
	}
	return jsonx.NewObject().
		Set("has_unread", len(unread) > 0).
		Set("unread_count", len(unread)).
		Set("messages", msgs).
		Set("has_pending_tasks", len(pending) > 0).
		Set("pending_tasks", ids).
		Set("cycle", cycle).
		Set("next_wait_ms", nextWaitMs(cycle+1)).
		Set("idle_capped", idleCapped)
}

// result puts ok first and adds channel_status unless already set.
func (s Service) result(p *jsonx.Object, code int) Result {
	out := jsonx.NewObject().Set("ok", true)
	for _, k := range p.Keys() {
		v, _ := p.Get(k)
		out.Set(k, v)
	}
	if _, ok := out.Get("channel_status"); !ok {
		var status any
		if doc, err := s.Store.Read(); err == nil {
			if v, has := doc.Get("status"); has && v != nil {
				status = questions.Cast(v)
			}
		}
		out.Set("channel_status", status)
	}
	return Result{Payload: out, Code: code}
}

// closeIfReady honours a satisfied @close: stamp it, stop the daemons, and
// return close_now.
func (s Service) closeIfReady(cycle int) (Result, bool) {
	doc, err := s.Store.Read()
	if err != nil || !CloseReady(doc) {
		return Result{}, false
	}
	s.Store.Mutate(func(d *jsonx.Object) error {
		if req := channel.CloseRequest(d); req != nil {
			d.Set("close_request", jsonx.NewObject().
				Set("message_id", req.String("id")).
				Set("closed_at", channel.Timestamp(channel.Now())))
		}
		return nil
	})
	stopped := false
	if s.StopBackground != nil {
		stopped = s.StopBackground()
	}
	p := jsonx.NewObject().
		Set("has_unread", false).
		Set("unread_count", 0).
		Set("messages", []any{}).
		Set("has_pending_tasks", false).
		Set("pending_tasks", []any{}).
		Set("cycle", cycle).
		Set("next_wait_ms", 0).
		Set("idle_capped", false).
		Set("close_now", true).
		Set("background_stopped", stopped)
	return s.result(p, 4), true
}

// CloseReady: an unconsumed @close exists, nothing is unread, no task is
// queued or running, and no question is open.
func CloseReady(doc *jsonx.Object) bool {
	if channel.CloseRequest(doc) == nil || len(channel.Unread(doc)) > 0 {
		return false
	}
	q, _ := doc.Get("questions_for_user")
	t, _ := doc.Get("tasks")
	for _, task := range tasks.Normalize(t) {
		switch task.String("status") {
		case "pending", "analysing", "working":
			return false
		}
	}
	return len(questions.Normalize(q)) == 0
}

// pendingTasks are the raw ids of tasks with status pending (not normalized,
// like the PHP loop, so a coach-queued task is never missed).
func pendingTasks(doc *jsonx.Object) []any {
	var ids []any
	for _, t := range doc.Array("tasks") {
		task, ok := t.(*jsonx.Object)
		if !ok || task.String("status") != "pending" {
			continue
		}
		id, _ := task.Get("id")
		ids = append(ids, id)
	}
	return ids
}

func (s Service) heartbeat() {
	s.Store.Mutate(func(d *jsonx.Object) error {
		coderState(d).Set("last_seen", channel.Timestamp(channel.Now()))
		return nil
	})
}

func (s Service) MarkSelfReminded() {
	s.Store.Mutate(func(d *jsonx.Object) error {
		now := channel.Timestamp(channel.Now())
		coderState(d).Set("last_seen", now).Set("last_self_reminder_at", now)
		return nil
	})
}

// coderState returns agents.coder, creating it (and agents) when missing.
func coderState(d *jsonx.Object) *jsonx.Object {
	agents := d.Object("agents")
	if agents == nil {
		agents = jsonx.NewObject()
		d.Set("agents", agents)
	}
	coder := agents.Object("coder")
	if coder == nil {
		coder = jsonx.NewObject()
		agents.Set("coder", coder)
	}
	return coder
}

func (s Service) SelfRemindDue(doc *jsonx.Object) bool {
	agents := doc.Object("agents")
	if agents == nil {
		return true
	}
	coder := agents.Object("coder")
	if coder == nil {
		return true
	}
	last := coder.String("last_self_reminder_at")
	if last == "" {
		return true
	}
	t, err := time.Parse(time.RFC3339, last)
	if err != nil {
		return true
	}
	return channel.Now().Sub(t) >= s.RemindEvery
}

func (s Service) slice() time.Duration {
	if s.WakeSlice > 0 {
		return s.WakeSlice
	}
	return time.Second
}

// fingerprint identifies the channel's current content. It hashes the bytes
// rather than trusting the modification time, which Windows can report late.
func (s Service) fingerprint() [32]byte {
	raw, err := os.ReadFile(s.Store.Path)
	if err != nil {
		return [32]byte{}
	}
	return sha256.Sum256(raw)
}

func (s Service) waitWithWake(wait time.Duration, baseline [32]byte) {
	for remaining := wait; remaining > 0; {
		step := s.slice()
		if step > remaining {
			step = remaining
		}
		time.Sleep(step)
		remaining -= step
		if s.fingerprint() != baseline {
			return
		}
	}
}

// PHPInt parses the leading integer of s like PHP's (int) cast; 0 if none.
func PHPInt(s string) int {
	end := 0
	for end < len(s) && (s[end] >= '0' && s[end] <= '9' || (end == 0 && (s[end] == '-' || s[end] == '+'))) {
		end++
	}
	n, _ := strconv.Atoi(s[:end])
	return n
}
