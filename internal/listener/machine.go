package listener

import (
	"encoding/json"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"
)

// Machine tags let several computers share one bot: with TETHER_MACHINE=alpha
// this listener takes only messages that start with @alpha (or reply to a
// message it sent, which starts with "[alpha]"). Telegram allows one reader
// at a time and forgets an update for everyone once a reader confirms it,
// so in this mode each listener reads briefly (no long poll) and confirms
// an update only after it has been visible for HoldFor, giving the other
// machines time to see it.

// DefaultHold is how long an update stays unconfirmed in machine mode.
const DefaultHold = 5 * time.Minute

// Route outcomes.
const (
	RouteMine     = "mine"     // for this machine (tag stripped)
	RouteOther    = "other"    // for another machine: skip quietly
	RouteUntagged = "untagged" // no tag: ignored silently
	RouteAll      = "all"      // @tasks/@pending/@completed, @close, @supervisor: every machine
)

var (
	anyTag   = regexp.MustCompile(`(?:^|\s)@([A-Za-z0-9_-]+)\b[:,]?`)
	replyTag = regexp.MustCompile(`^\[([A-Za-z0-9_-]+)\] `)
	allTags  = map[string]bool{"status": true, "tasks": true, "pending": true, "completed": true, "close": true, "supervisor": true}
)

// Route decides who a message is for. text is the message text or caption,
// replied the text of the message it replies to ("" if none). The machine
// tag can be anywhere in the text ("run the tests @alpha"); a word like
// me@alpha.com is not a tag.
func Route(text, replied, machine string) (rest, route string) {
	t := strings.ReplaceAll(text, "＠", "@") // full-width @ from some keyboards
	other, all := false, false
	for _, m := range anyTag.FindAllStringSubmatchIndex(t, -1) {
		tag := strings.ToLower(t[m[2]:m[3]])
		switch {
		case tag == machine:
			return stripTag(t, machine), RouteMine
		case allTags[tag]:
			all = true
		default:
			other = true
		}
	}
	if other {
		return text, RouteOther
	}
	if all {
		return text, RouteAll
	}
	if m := replyTag.FindStringSubmatch(strings.TrimSpace(replied)); m != nil {
		if strings.ToLower(m[1]) == machine {
			return text, RouteMine
		}
		return text, RouteOther
	}
	return text, RouteUntagged
}

// stripTag removes this machine's tag (wherever it is) from text built for
// the channel, tidying the spaces and a trailing ":" or "," it leaves.
func stripTag(text, machine string) string {
	text = strings.ReplaceAll(text, "＠", "@")
	out := anyTag.ReplaceAllStringFunc(text, func(m string) string {
		sub := anyTag.FindStringSubmatch(m)
		if strings.ToLower(sub[1]) == machine {
			return sub[0][:len(sub[0])-len(strings.TrimLeft(sub[0], " \t\n"))] // keep the space before it
		}
		return m
	})
	out = strings.Join(strings.Fields(out), " ")
	return strings.TrimLeft(out, ":, ")
}

// seenFile records when each unconfirmed update was first seen.
func (l Listener) seenFile() string {
	return filepath.Join(l.Layout.RuntimeDir(), "telegram_seen.json")
}

func (l Listener) loadSeen() map[int]int64 {
	seen := map[int]int64{}
	b, err := os.ReadFile(l.seenFile())
	if err != nil {
		return seen
	}
	raw := map[string]int64{}
	if json.Unmarshal(b, &raw) == nil {
		for k, v := range raw {
			if id, err := strconv.Atoi(k); err == nil {
				seen[id] = v
			}
		}
	}
	return seen
}

func (l Listener) saveSeen(seen map[int]int64) {
	raw := map[string]int64{}
	for id, t := range seen {
		raw[strconv.Itoa(id)] = t
	}
	b, _ := json.Marshal(raw)
	os.MkdirAll(filepath.Dir(l.seenFile()), 0o775)
	os.WriteFile(l.seenFile(), b, 0o644)
}

// SettledOffset is the highest update id that can be confirmed: it and every
// earlier unconfirmed update were first seen at least hold ago.
func SettledOffset(stored int, seen map[int]int64, now time.Time, hold time.Duration) int {
	ids := make([]int, 0, len(seen))
	for id := range seen {
		if id > stored {
			ids = append(ids, id)
		}
	}
	sort.Ints(ids)
	best := stored
	for _, id := range ids {
		if now.Sub(time.Unix(seen[id], 0)) < hold {
			break
		}
		best = id
	}
	return best
}

// Hold is how long machine mode keeps updates unconfirmed.
func (l Listener) Hold() time.Duration {
	if l.HoldFor > 0 {
		return l.HoldFor
	}
	return DefaultHold
}

// repliedText is the text a reply points at: the message text or caption,
// or a poll's question (polls carry the machine tag there).
func repliedText(reply map[string]any) string {
	if t, ok := textOf(reply); ok && t != "" {
		return t
	}
	if poll, ok := reply["poll"].(map[string]any); ok {
		q, _ := poll["question"].(string)
		return q
	}
	return ""
}

// snippet is the start of text for the log, so ignored messages can be
// checked later without storing them.
func snippet(text string) string {
	r := []rune(strings.TrimSpace(text))
	if len(r) > 40 {
		return string(r[:40]) + "..."
	}
	return string(r)
}
