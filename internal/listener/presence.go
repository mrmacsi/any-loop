package listener

import (
	"context"
	"fmt"
	"net/url"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/mrmacsi/any-loop/internal/telegram"
)

// Presence keeps one pinned message in the chat that lists the machines
// whose listeners are running, so the human sees how many are connected:
//
//	Devices online: 2
//	alpha · 13:47 UTC
//	beta · 13:46 UTC
//
// Each machine refreshes its own line about once a minute; a line older than
// PresenceStale is dropped by whichever machine updates next, so a machine
// that crashed or lost its network falls off on its own.
type Presence struct {
	Client  telegram.Client
	ChatID  string
	Machine string
}

const (
	presenceTitle = "Devices online"
	// PresenceStale is how long a machine stays listed without a refresh.
	PresenceStale = 3 * time.Minute
	// PresenceEvery is how often a running listener refreshes its line.
	PresenceEvery = time.Minute
)

type device struct {
	name string
	at   time.Time
}

var presenceLine = regexp.MustCompile(`^(\S+) · (\d{2}):(\d{2}) UTC$`)

// ParsePresence reads the device lines of a presence message. Times carry no
// date, so a time later than now is taken as yesterday.
func ParsePresence(text string, now time.Time) []device {
	now = now.UTC()
	var out []device
	for _, line := range strings.Split(text, "\n") {
		m := presenceLine.FindStringSubmatch(strings.TrimSpace(line))
		if m == nil {
			continue
		}
		h, _ := strconv.Atoi(m[2])
		mi, _ := strconv.Atoi(m[3])
		at := time.Date(now.Year(), now.Month(), now.Day(), h, mi, 0, 0, time.UTC)
		if at.After(now.Add(time.Minute)) {
			at = at.Add(-24 * time.Hour)
		}
		out = append(out, device{name: m[1], at: at})
	}
	return out
}

// MergePresence drops stale lines and sets (or removes) machine's own line.
func MergePresence(devs []device, machine string, now time.Time, remove bool) []device {
	now = now.UTC()
	var out []device
	for _, d := range devs {
		if d.name == machine || now.Sub(d.at) > PresenceStale {
			continue
		}
		out = append(out, d)
	}
	if !remove {
		out = append(out, device{name: machine, at: now.Truncate(time.Minute)})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].name < out[j].name })
	return out
}

// RenderPresence is the message text for devs.
func RenderPresence(devs []device) string {
	lines := []string{fmt.Sprintf("%s: %d", presenceTitle, len(devs))}
	for _, d := range devs {
		lines = append(lines, d.name+" · "+d.at.UTC().Format("15:04")+" UTC")
	}
	return strings.Join(lines, "\n")
}

// Update refreshes this machine's line (or removes it) in the pinned
// presence message, creating and pinning one when there is none.
func (p Presence) Update(ctx context.Context, remove bool) error {
	c := p.Client
	c.Tag = "" // the shared message belongs to no single machine
	msgID, text := 0, ""
	resp, err := c.Call(ctx, "getChat", url.Values{"chat_id": {p.ChatID}}, 15*time.Second)
	if err != nil {
		return err
	}
	if res, ok := resp.Result().(map[string]any); ok {
		if pinned, ok := res["pinned_message"].(map[string]any); ok {
			if t, _ := pinned["text"].(string); strings.HasPrefix(t, presenceTitle) {
				msgID, text = intOf(pinned["message_id"]), t
			}
		}
	}
	now := time.Now()
	devs := MergePresence(ParsePresence(text, now), p.Machine, now, remove)
	body := RenderPresence(devs)
	if msgID != 0 {
		if body == text {
			return nil
		}
		r, err := c.Call(ctx, "editMessageText", url.Values{
			"chat_id": {p.ChatID}, "message_id": {strconv.Itoa(msgID)}, "text": {body},
		}, 15*time.Second)
		if err != nil {
			return err
		}
		if r.OK {
			return nil
		}
		// Deleted by the human, or too old to edit: post a fresh one.
	}
	if remove && len(devs) == 0 {
		return nil
	}
	r, err := c.Call(ctx, "sendMessage", url.Values{
		"chat_id": {p.ChatID}, "text": {body}, "disable_notification": {"true"},
	}, 15*time.Second)
	if err != nil {
		return err
	}
	sent, _ := r.Result().(map[string]any)
	id := intOf(sent["message_id"])
	if !r.OK || id == 0 {
		return fmt.Errorf("could not post the devices message (HTTP %d)", r.Status)
	}
	_, err = c.Call(ctx, "pinChatMessage", url.Values{
		"chat_id": {p.ChatID}, "message_id": {strconv.Itoa(id)}, "disable_notification": {"true"},
	}, 15*time.Second)
	return err
}
