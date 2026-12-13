// Package notifier builds and sends the agent's Telegram messages: the
// status summary (tasks, questions, next steps, analysis), long-text
// splitting, and questions with options sent as native polls.
package notifier

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/url"
	"os"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/mrmacsi/any-loop/internal/channel"
	"github.com/mrmacsi/any-loop/internal/jsonx"
	"github.com/mrmacsi/any-loop/internal/questions"
	"github.com/mrmacsi/any-loop/internal/tasks"
	"github.com/mrmacsi/any-loop/internal/telegram"
)

// Telegram limits: a text message holds 4096 characters, a caption 1024.
const (
	TextMax    = 4096
	CaptionMax = 1024
)

// phpTrimSet is what PHP's trim/rtrim/ltrim strip by default.
const phpTrimSet = " \t\n\r\x00\x0B"

// SplitAt cuts text into a head of at most limit characters and the rest,
// breaking on the last newline when that keeps at least half the limit.
func SplitAt(text string, limit int) (string, string) {
	r := []rune(text)
	if len(r) <= limit {
		return text, ""
	}
	head := r[:limit]
	bp := -1
	for i := len(head) - 1; i >= 0; i-- {
		if head[i] == '\n' {
			bp = i
			break
		}
	}
	var h, t string
	if bp >= 0 && bp >= limit/2 {
		h, t = string(r[:bp]), string(r[bp+1:])
	} else {
		h, t = string(head), string(r[limit:])
	}
	return strings.TrimRight(h, phpTrimSet), strings.TrimLeft(t, phpTrimSet)
}

// Sender sends to one chat.
type Sender struct {
	Client telegram.Client
	ChatID string
	// Buttons sends questions as a message with tap-to-answer buttons
	// instead of a native poll.
	Buttons bool
}

// SendTextChunks sends text as one or more messages within the text limit.
// On an API refusal it returns ok false and the failing response; a network
// error is returned as err.
func (s Sender) SendTextChunks(ctx context.Context, text string) (ok bool, failure *telegram.Response, err error) {
	remaining := strings.Trim(text, phpTrimSet)
	limit := TextMax - len([]rune(s.Client.Prefix())) // room for the machine tag
	for remaining != "" {
		var chunk string
		chunk, remaining = SplitAt(remaining, limit)
		if strings.Trim(chunk, phpTrimSet) == "" {
			break
		}
		resp, err := s.Client.Call(ctx, "sendMessage", url.Values{
			"chat_id":                  {s.ChatID},
			"text":                     {chunk},
			"disable_web_page_preview": {"true"},
		}, 15*time.Second)
		if err != nil {
			return false, nil, err
		}
		if !resp.OK {
			return false, &resp, nil
		}
	}
	return true, nil, nil
}

// DescribeFailure explains a refused send, including the fix when the human
// never started a chat with the bot.
func DescribeFailure(failure *telegram.Response, role string) string {
	if failure == nil {
		return ""
	}
	code := fmt.Sprint(failure.Status)
	if v, ok := failure.Body["error_code"]; ok && v != nil {
		code = fmt.Sprint(v)
	}
	desc, _ := failure.Body["description"].(string)
	detail := " (HTTP " + code
	if desc != "" {
		detail += ": " + desc
	}
	detail += ")"
	if strings.Contains(desc, "chat not found") || strings.Contains(desc, "can't initiate conversation") || strings.Contains(desc, "bot was blocked") {
		who := "this bot"
		if role == "supervisor" {
			who = "the supervisor bot"
		}
		detail += " — open Telegram and press Start (or send any message) to " + who + ", then retry. A bot cannot message you until you start a chat with it."
	}
	return detail
}

// ReasoningBlock is "Analysis:" and the agent_reasoning strings.
func ReasoningBlock(reasoning any) string {
	items := values(reasoning)
	if len(items) == 0 {
		return ""
	}
	lines := []string{"Analysis:"}
	for _, it := range items {
		if s, ok := it.(string); ok && strings.Trim(s, phpTrimSet) != "" {
			lines = append(lines, "- "+strings.Trim(s, phpTrimSet))
		}
	}
	if len(lines) == 1 {
		return ""
	}
	return strings.Join(lines, "\n")
}

// TasksBlock lists finished tasks first, then the active and pending ones.
func TasksBlock(value any) string {
	ts := tasks.Normalize(value)
	var done, open []string
	for _, t := range ts {
		switch st := t.String("status"); st {
		case "completed":
			done = append(done, "- [done] "+t.String("description"))
		case "working", "analysing", "pending":
			open = append(open, "- ["+st+"] "+t.String("description"))
		}
	}
	if len(done)+len(open) == 0 {
		return ""
	}
	return strings.Join(append(append([]string{"Tasks:"}, done...), open...), "\n")
}

// BodyLines is the shared body (tasks, questions, next, analysis). Questions
// already sent as polls (in pollState) are left out.
func BodyLines(doc *jsonx.Object, pollState *jsonx.Object) []string {
	var lines []string
	if b := TasksBlock(get(doc, "tasks")); b != "" {
		lines = append(lines, "", b)
	}

	if qs := values(get(doc, "questions_for_user")); len(qs) > 0 {
		polled := map[string]bool{}
		for _, k := range pollState.Keys() {
			if meta := pollState.Object(k); meta != nil {
				if d, ok := meta.Get("dedup"); ok && d != nil {
					polled[questions.Cast(d)] = true
				}
			}
		}
		var rows []string
		for _, q := range qs {
			if s, ok := q.(string); ok {
				if t := strings.Trim(s, phpTrimSet); t != "" {
					rows = append(rows, t)
				}
				continue
			}
			obj, ok := q.(*jsonx.Object)
			if !ok {
				continue
			}
			key := "q:" + questions.Cast(get(obj, "id")) + "@" + questions.Cast(get(obj, "asked_at"))
			if len(QuestionOptions(obj)) >= 2 && polled[key] {
				continue
			}
			id := "-"
			if v, ok := obj.Get("id"); ok && v != nil {
				id = questions.Cast(v)
			}
			text := questions.Cast(get(obj, "question"))
			rec := get(obj, "recommendation")
			if rec != nil && !(isString(rec) && rec.(string) == "") {
				rows = append(rows, id+". "+text+" (Rec: "+questions.Cast(rec)+")")
			} else {
				rows = append(rows, id+". "+text)
			}
		}
		if len(rows) > 0 {
			lines = append(append(lines, "", "Questions:"), rows...)
		}
	}

	if next := values(get(doc, "next_actions")); len(next) > 0 {
		lines = append(lines, "", "Next:")
		for _, a := range next {
			if s, ok := a.(string); ok {
				lines = append(lines, "- "+s)
			}
		}
	}

	if b := ReasoningBlock(get(doc, "agent_reasoning")); b != "" {
		lines = append(lines, "", b)
	}
	return lines
}

// AppendSummary adds the body to a custom message unless it already carries
// a Tasks:, Questions: or Analysis: block.
func AppendSummary(caption string, doc, pollState *jsonx.Object) string {
	body := strings.Trim(strings.Join(BodyLines(doc, pollState), "\n"), phpTrimSet)
	if body == "" {
		return caption
	}
	lower := strings.ToLower(caption)
	if strings.Contains(lower, "tasks:") || strings.Contains(lower, "questions:") || strings.Contains(lower, "analysis:") {
		return caption
	}
	caption = strings.Trim(caption, phpTrimSet)
	if caption == "" {
		return body
	}
	return caption + "\n\n" + body
}

// Summarize is the full channel summary.
func Summarize(doc, pollState *jsonx.Object) string {
	status := "unknown"
	if v, ok := doc.Get("status"); ok && v != nil {
		status = questions.Cast(v)
	}
	lines := append([]string{"Tether Update", "Status: " + status}, BodyLines(doc, pollState)...)
	return strings.Join(lines, "\n")
}

// Option is one poll choice.
type Option struct{ Key, Label string }

// QuestionOptions reads a question's options: strings get letters a, b, c...
// (or their object key), and {key?, label} entries keep their key.
func QuestionOptions(q *jsonx.Object) []Option {
	raw, _ := q.Get("options")
	type entry struct {
		key   string
		isInt bool
		val   any
	}
	var entries []entry
	switch x := raw.(type) {
	case []any:
		for i, v := range x {
			entries = append(entries, entry{strconv.Itoa(i), true, v})
		}
	case *jsonx.Object:
		for _, k := range x.Keys() {
			v, _ := x.Get(k)
			_, err := strconv.Atoi(k)
			entries = append(entries, entry{k, err == nil && strconv.Itoa(mustAtoi(k)) == k, v})
		}
	}
	var out []Option
	i := 0
	for _, e := range entries {
		letter := strconv.Itoa(i)
		if i < 26 {
			letter = string(rune('a' + i))
		}
		var key, label string
		switch v := e.val.(type) {
		case *jsonx.Object:
			l, has := v.Get("label")
			if !has || l == nil {
				continue
			}
			label = questions.Cast(l)
			key = letter
			if k, ok := v.Get("key"); ok && k != nil {
				key = questions.Cast(k)
			}
		case string:
			label = v
			key = e.key
			if e.isInt {
				key = letter
			}
		default:
			continue
		}
		// A label already written as "a) left" must not become "a) a) left".
		if strings.HasPrefix(strings.ToLower(label), strings.ToLower(key)+")") {
			label = strings.TrimLeft(label[len(key)+1:], phpTrimSet+"\f")
		}
		out = append(out, Option{key, label})
		i++
	}
	return out
}

// LoadPollState reads runtime/poll_state.json (poll id -> metadata).
func LoadPollState(path string) *jsonx.Object {
	raw, err := os.ReadFile(path)
	if err != nil {
		return jsonx.NewObject()
	}
	obj, err := jsonx.DecodeObject(raw)
	if err != nil {
		return jsonx.NewObject()
	}
	return obj
}

// SendQuestionPolls sends every question with two or more options as a
// native poll (once per question id + asked_at), then a hint that a typed
// "Q<id>: <letter>" works too. Returns the question ids sent.
func (s Sender) SendQuestionPolls(ctx context.Context, doc *jsonx.Object, statePath string) []string {
	qs := values(get(doc, "questions_for_user"))
	if len(qs) == 0 {
		return nil
	}
	state := LoadPollState(statePath)
	seen := map[string]bool{}
	for _, k := range state.Keys() {
		if meta := state.Object(k); meta != nil {
			if d, ok := meta.Get("dedup"); ok && d != nil {
				seen[questions.Cast(d)] = true
			}
		}
	}

	var sent []string
	for _, q := range qs {
		obj, ok := q.(*jsonx.Object)
		if !ok {
			continue
		}
		opts := QuestionOptions(obj)
		if len(opts) < 2 {
			continue
		}
		qid := questions.Cast(get(obj, "id"))
		dedup := "q:" + qid + "@" + questions.Cast(get(obj, "asked_at"))
		if seen[dedup] {
			continue
		}
		text := strings.Trim(questions.Cast(get(obj, "question")), phpTrimSet)
		if s.Buttons {
			stateID, meta, ok := s.sendButtons(ctx, qid, text, opts)
			if !ok {
				continue
			}
			state.Set(stateID, meta.Set("dedup", dedup))
			seen[dedup] = true
			sent = append(sent, qid)
			continue
		}
		pollQuestion := text
		if len([]rune(text)) > 280 {
			prefix := ""
			if qid != "" {
				prefix = "Q" + qid + ". "
			}
			s.Client.Call(ctx, "sendMessage", url.Values{
				"chat_id": {s.ChatID}, "text": {prefix + text}, "disable_web_page_preview": {"true"},
			}, 15*time.Second)
			pollQuestion = "Pick one option"
			if qid != "" {
				pollQuestion = "Q" + qid + ": Pick one option"
			}
		}

		keys, labels, choices := []any{}, []any{}, []any{}
		for _, o := range opts {
			keys = append(keys, o.Key)
			labels = append(labels, o.Label)
			choices = append(choices, truncate(o.Key+") "+o.Label, 100))
		}
		encoded, _ := jsonx.Compact(choices)
		resp, err := s.Client.Call(ctx, "sendPoll", url.Values{
			"chat_id":                 {s.ChatID},
			"question":                {truncate(pollQuestion, 300)},
			"options":                 {strings.ReplaceAll(string(encoded), "/", `\/`)},
			"is_anonymous":            {"false"},
			"allows_multiple_answers": {"false"},
		}, 20*time.Second)
		if err != nil || !resp.OK {
			continue
		}
		res, _ := resp.Result().(map[string]any)
		pollObj, _ := res["poll"].(map[string]any)
		pollID := fmt.Sprint(pollObj["id"])
		if pollObj == nil || pollObj["id"] == nil || pollID == "" {
			continue
		}
		messageID := 0
		if n, ok := res["message_id"].(float64); ok {
			messageID = int(n)
		}
		state.Set(pollID, jsonx.NewObject().
			Set("dedup", dedup).
			Set("question_id", qid).
			Set("keys", keys).
			Set("labels", labels).
			Set("chat_id", s.ChatID).
			Set("message_id", messageID).
			Set("created_at", channel.Timestamp(channel.Now())).
			Set("answered", false))
		seen[dedup] = true
		sent = append(sent, qid)
	}

	if state.Len() > 30 {
		ids := state.Keys()
		sort.SliceStable(ids, func(a, b int) bool {
			return state.Object(ids[a]).String("created_at") < state.Object(ids[b]).String("created_at")
		})
		trimmed := jsonx.NewObject()
		for _, id := range ids[len(ids)-30:] {
			v, _ := state.Get(id)
			trimmed.Set(id, v)
		}
		state = trimmed
	}
	if b, err := jsonx.Pretty(state); err == nil {
		os.WriteFile(statePath, append(b, '\n'), 0o644)
	}

	if len(sent) > 0 {
		var examples []string
		for i, qid := range sent {
			if qid == "" {
				qid = strconv.Itoa(i + 1)
			}
			examples = append(examples, "Q"+qid+": a")
			if len(examples) >= 2 {
				break
			}
		}
		tap := "tap a poll option"
		if s.Buttons {
			tap = "tap a button"
		}
		hint := "You can " + tap + ", OR just reply by text.\n" +
			"Format: Q<number>: <letter>  (e.g. " + strings.Join(examples, ", ") + ").\n" +
			"Answer several at once however you like - all on one line or on separate lines."
		s.Client.Call(ctx, "sendMessage", url.Values{
			"chat_id": {s.ChatID}, "text": {hint}, "disable_web_page_preview": {"true"},
		}, 15*time.Second)
	}
	return sent
}

func truncate(s string, n int) string {
	r := []rune(s)
	if len(r) > n {
		return string(r[:n])
	}
	return s
}

// values returns a list's items or an object's values (PHP arrays of both kinds).
func values(v any) []any {
	switch x := v.(type) {
	case []any:
		return x
	case *jsonx.Object:
		out := make([]any, 0, x.Len())
		for _, k := range x.Keys() {
			val, _ := x.Get(k)
			out = append(out, val)
		}
		return out
	}
	return nil
}

func get(o *jsonx.Object, key string) any {
	v, _ := o.Get(key)
	return v
}

func isString(v any) bool { _, ok := v.(string); return ok }

func mustAtoi(s string) int { n, _ := strconv.Atoi(s); return n }

// ButtonPrefix starts the callback data of an answer button:
// "ans:<token>:<option index>".
const ButtonPrefix = "ans:"

// ButtonStateID is the poll_state key of a button question.
func ButtonStateID(token string) string { return "btn-" + token }

// ParseButton reads an answer button's callback data.
func ParseButton(data string) (token string, idx int, ok bool) {
	rest, found := strings.CutPrefix(data, ButtonPrefix)
	if !found {
		return "", 0, false
	}
	token, num, found := strings.Cut(rest, ":")
	n, err := strconv.Atoi(num)
	if !found || token == "" || err != nil || n < 0 {
		return "", 0, false
	}
	return token, n, true
}

// QuestionText is how a button question reads in the chat.
func QuestionText(qid, text string) string {
	if qid == "" {
		return text
	}
	return "Q" + qid + ". " + text
}

// sendButtons sends one question with an answer button per option and
// returns its poll_state entry (without dedup).
func (s Sender) sendButtons(ctx context.Context, qid, text string, opts []Option) (string, *jsonx.Object, bool) {
	b := make([]byte, 6)
	if _, err := rand.Read(b); err != nil {
		return "", nil, false
	}
	token := hex.EncodeToString(b)
	var rows [][]map[string]string
	keys, labels := []any{}, []any{}
	for i, o := range opts {
		keys = append(keys, o.Key)
		labels = append(labels, o.Label)
		rows = append(rows, []map[string]string{{
			"text":          truncate(o.Key+") "+o.Label, 64),
			"callback_data": ButtonPrefix + token + ":" + strconv.Itoa(i),
		}})
	}
	markup, _ := json.Marshal(map[string]any{"inline_keyboard": rows})
	body := QuestionText(qid, text)
	resp, err := s.Client.Call(ctx, "sendMessage", url.Values{
		"chat_id":                  {s.ChatID},
		"text":                     {truncate(body, 4000)},
		"reply_markup":             {string(markup)},
		"disable_web_page_preview": {"true"},
	}, 20*time.Second)
	if err != nil || !resp.OK {
		return "", nil, false
	}
	messageID := 0
	if res, ok := resp.Result().(map[string]any); ok {
		if n, ok := res["message_id"].(float64); ok {
			messageID = int(n)
		}
	}
	return ButtonStateID(token), jsonx.NewObject().
		Set("kind", "buttons").
		Set("question_id", qid).
		Set("text", truncate(body, 4000)).
		Set("keys", keys).
		Set("labels", labels).
		Set("chat_id", s.ChatID).
		Set("message_id", messageID).
		Set("created_at", channel.Timestamp(channel.Now())).
		Set("answered", false), true
}
