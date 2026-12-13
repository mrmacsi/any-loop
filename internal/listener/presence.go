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
	// Out and Got go on this machine's line: messages it sent to other
	// machines that are not delivered yet, and the ones it received (see
	// relay.go).
	Out []RelayRef
	Got []int
}

// RelayRef is one machine-to-machine message: who it is for and the chat
// message that carries it.
type RelayRef struct {
	To string
	ID int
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
	out  []RelayRef // not yet delivered messages to other machines
	got  []int      // message ids this machine received
}

// A line is "name · 13:47 UTC", optionally followed by
// " · out win:4521,pi:4530" and " · got 4519".
var (
	presenceLine = regexp.MustCompile(`^(\S+) · (\d{2}):(\d{2}) UTC((?: · .*)?)$`)
	outRef       = regexp.MustCompile(`^([A-Za-z0-9_-]+):(\d+)$`)
)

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
		d := device{name: m[1], at: at}
		for _, part := range strings.Split(m[4], " · ") {
			switch {
			case strings.HasPrefix(part, "out "):
				for _, ref := range strings.Split(strings.TrimPrefix(part, "out "), ",") {
					if r := outRef.FindStringSubmatch(strings.TrimSpace(ref)); r != nil {
						id, _ := strconv.Atoi(r[2])
						d.out = append(d.out, RelayRef{To: r[1], ID: id})
					}
				}
			case strings.HasPrefix(part, "got "):
				for _, f := range strings.Split(strings.TrimPrefix(part, "got "), ",") {
					if id, err := strconv.Atoi(strings.TrimSpace(f)); err == nil && id > 0 {
						d.got = append(d.got, id)
					}
				}
			}
		}
		out = append(out, d)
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
		line := d.name + " · " + d.at.UTC().Format("15:04") + " UTC"
		if len(d.out) > 0 {
			refs := make([]string, len(d.out))
			for i, r := range d.out {
				refs[i] = r.To + ":" + strconv.Itoa(r.ID)
			}
			line += " · out " + strings.Join(refs, ",")
		}
		if len(d.got) > 0 {
			ids := make([]string, len(d.got))
			for i, id := range d.got {
				ids[i] = strconv.Itoa(id)
			}
			line += " · got " + strings.Join(ids, ",")
		}
		lines = append(lines, line)
	}
	return strings.Join(lines, "\n")
}

// Update refreshes this machine's line (or removes it) in the pinned
// presence message, creating and pinning one when there is none.
func (p Presence) Update(ctx context.Context, remove bool) error {
	_, err := p.Sync(ctx, remove)
	return err
}

// Sync is Update that also returns the lines it wrote (every machine still
// online), so the caller can pick up messages other machines sent it.
func (p Presence) Sync(ctx context.Context, remove bool) ([]device, error) {
	c := p.Client
	c.Tag = "" // the shared message belongs to no single machine
	msgID, text := 0, ""
	resp, err := c.Call(ctx, "getChat", url.Values{"chat_id": {p.ChatID}}, 15*time.Second)
	if err != nil {
		return nil, err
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
	for i := range devs {
		if devs[i].name == p.Machine {
			devs[i].out, devs[i].got = p.Out, p.Got
		}
	}
	body := RenderPresence(devs)
	if msgID != 0 {
		if body == text {
			return devs, nil
		}
		r, err := c.Call(ctx, "editMessageText", url.Values{
			"chat_id": {p.ChatID}, "message_id": {strconv.Itoa(msgID)}, "text": {body},
		}, 15*time.Second)
		if err != nil {
			return nil, err
		}
		if r.OK {
			return devs, nil
		}
		// Deleted by the human, or too old to edit: post a fresh one.
	}
	if remove && len(devs) == 0 {
		return devs, nil
	}
	r, err := c.Call(ctx, "sendMessage", url.Values{
		"chat_id": {p.ChatID}, "text": {body}, "disable_notification": {"true"},
	}, 15*time.Second)
	if err != nil {
		return nil, err
	}
	sent, _ := r.Result().(map[string]any)
	id := intOf(sent["message_id"])
	if !r.OK || id == 0 {
		return nil, fmt.Errorf("could not post the devices message (HTTP %d)", r.Status)
	}
	_, err = c.Call(ctx, "pinChatMessage", url.Values{
		"chat_id": {p.ChatID}, "message_id": {strconv.Itoa(id)}, "disable_notification": {"true"},
	}, 15*time.Second)
	return devs, err
}
