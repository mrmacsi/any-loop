// Package listener mirrors Telegram into the channel: one getUpdates batch at
// a time, with poll votes turned into answers, images and voice notes saved
// to the inbox, reply context folded in, @tasks/@pending/@completed answered
// directly, and coach/coder routing in a shared group.
package listener

import (
	"context"
	"encoding/json"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/mrmacsi/any-loop/internal/channel"
	"github.com/mrmacsi/any-loop/internal/checklist"
	"github.com/mrmacsi/any-loop/internal/jsonx"
	"github.com/mrmacsi/any-loop/internal/notifier"
	"github.com/mrmacsi/any-loop/internal/paths"
	"github.com/mrmacsi/any-loop/internal/questions"
	"github.com/mrmacsi/any-loop/internal/tasks"
	"github.com/mrmacsi/any-loop/internal/telegram"
	"github.com/mrmacsi/any-loop/internal/voice"
)

// Listener reads one bot's updates for one chat.
type Listener struct {
	Client      telegram.Client
	ChatID      string
	Role        string // coder (default) or coach
	CoachHandle string // lowercase "@handle", "" disables @mention routing
	Store       channel.Store
	Layout      paths.Layout
	OffsetFile  string
	Log         func(string)
	Env         func(string) (string, bool)
	// Machine (TETHER_MACHINE) shares the bot with other machines: only
	// messages tagged @<Machine> are taken. "" takes every message.
	Machine string
	HoldFor time.Duration // machine mode: how long updates stay unconfirmed
	// Owners are the Telegram user ids allowed to give orders (see Owners).
	// nil turns the owner lock off.
	Owners map[string]bool
	// StatusCard builds the @status reply; nil leaves @status to the agent.
	StatusCard func() string
	// TypePrompt submits a /type message to Claude Code Desktop.
	TypePrompt func(context.Context, string) error
}

type msg = map[string]any

// PollOnce fetches one batch and returns how many messages it wrote.
func (l Listener) PollOnce(ctx context.Context) int {
	offset := l.readOffset()
	// Machine mode reads without waiting, so machines sharing the bot take
	// turns instead of blocking each other (HTTP 409).
	wait, limit := "30", 40*time.Second
	var seen map[int]int64
	if l.Machine != "" {
		wait, limit = "0", 15*time.Second
		seen = l.loadSeen()
	}
	resp, err := l.Client.Call(ctx, "getUpdates", url.Values{
		"offset":          {strconv.Itoa(offset + 1)},
		"timeout":         {wait},
		"allowed_updates": {`["message","poll_answer","callback_query"]`},
	}, limit)
	if err != nil {
		l.Log("Poll failed: " + err.Error())
		return 0
	}
	if resp.Status == 429 {
		retry := 5
		if p, ok := resp.Body["parameters"].(map[string]any); ok {
			if n, ok := p["retry_after"].(float64); ok {
				retry = int(n)
			}
		}
		l.Log(fmt.Sprintf("Rate limited. Sleeping %ds.", retry))
		time.Sleep(time.Duration(max(1, retry)) * time.Second)
		return 0
	}
	if !resp.OK {
		l.Log(fmt.Sprintf("getUpdates non-2xx: HTTP %d", resp.Status))
		return 0
	}

	updates, _ := resp.Body["result"].([]any)
	written := 0
	for _, u := range updates {
		update, _ := u.(map[string]any)
		updateID := intOf(update["update_id"])
		if seen != nil {
			if _, done := seen[updateID]; done {
				continue // handled (or skipped) on an earlier read
			}
			seen[updateID] = time.Now().Unix()
		}

		if cq, ok := update["callback_query"].(map[string]any); ok {
			if l.Role != "coach" && l.handleButton(ctx, updateID, cq) {
				written++
			}
			continue
		}

		if pa, ok := update["poll_answer"].(map[string]any); ok {
			if voter, _ := pa["user"].(map[string]any); !l.allowed(voter) {
				l.Log(fmt.Sprintf("Ignored poll vote from %s (update %d).", describeUser(voter), updateID))
				continue
			}
			if l.Role != "coach" && l.handlePollAnswer(pa) {
				written++
			}
			continue
		}

		message, _ := update["message"].(map[string]any)
		chat, _ := message["chat"].(map[string]any)
		from, _ := message["from"].(map[string]any)
		if strOf(chat["id"]) != l.ChatID {
			// Someone else writing to the bot in their own chat.
			if from != nil && l.Owners != nil && !l.allowed(from) {
				raw, _ := textOf(message)
				l.stranger(ctx, updateID, from, raw)
			}
			continue
		}
		if !l.allowed(from) {
			raw, _ := textOf(message)
			l.stranger(ctx, updateID, from, raw)
			continue
		}

		reply, _ := message["reply_to_message"].(map[string]any)
		if text, ok := message["text"].(string); ok && l.handleType(ctx, updateID, text, repliedText(reply)) {
			continue
		}
		if strOf(chat["type"]) != "private" {
			coachAddressed := l.coachAddressed(message)
			if (l.Role == "coach") != coachAddressed {
				continue
			}
		}

		route := RouteMine
		if l.Machine != "" {
			raw, _ := textOf(message)
			replied := ""
			if reply != nil {
				replied = repliedText(reply)
			}
			_, route = Route(raw, replied, l.Machine)
			if route == RouteOther {
				l.Log(fmt.Sprintf("Skipped message for another machine (update %d): %q", updateID, snippet(raw)))
				continue
			}
			if route == RouteUntagged {
				// Silently: the chat must not tell anyone how to address it.
				l.Log(fmt.Sprintf("Ignored untagged message (update %d): %q", updateID, snippet(raw)))
				continue
			}
		}
		if asked := FileCommand(textOrEmpty(message, route, l.Machine)); asked != "" && l.Role != "coach" {
			l.sendProjectFile(ctx, updateID, asked)
			continue
		}

		image := l.extractImage(ctx, updateID, message)
		if image == "" && reply != nil {
			image = l.extractImage(ctx, updateID, reply)
		}
		file := l.extractFile(ctx, updateID, message)

		text, hasText := textOf(message)
		if route == RouteMine && l.Machine != "" {
			text = stripTag(text, l.Machine)
		}
		if image != "" && (!hasText || text == "") {
			text, hasText = "[image]", true
		}
		if file != "" {
			if !hasText || text == "" {
				text, hasText = "[file: "+file+"]", true
			} else {
				text += " [file: " + file + "]"
			}
		}

		audioSource, audioFromReply := message, false
		if !hasAudio(message) && reply != nil && hasAudio(reply) {
			audioSource, audioFromReply = reply, true
		}
		if hasAudio(audioSource) {
			transcript, saved := l.extractVoice(ctx, updateID, audioSource)
			caption := ""
			if hasText && text != "" && text != "[image]" {
				caption = text + " — "
			}
			switch {
			case transcript != "":
				text, hasText = "[voice] "+caption+transcript, true
			case saved != "" && !audioFromReply:
				// Not turned into text: the agent still gets the audio file.
				text, hasText = "[voice note: "+saved+", not transcribed] "+strings.TrimSuffix(caption, " — "), true
				text = strings.TrimSpace(text)
			}
		}

		if !audioFromReply && reply != nil {
			if quoted := replyContext(reply); quoted != "" {
				if hasText && text != "" && text != "[image]" {
					text += ` (in reply to: "` + quoted + `")`
				} else {
					prefix := ""
					if text == "[image]" {
						prefix = "[image] "
					}
					text, hasText = prefix+`(in reply to: "`+quoted+`")`, true
				}
			}
		}

		if image != "" && hasText && !strings.Contains(text, image) {
			text += " [image: " + image + "]"
		}
		if !hasText || text == "" {
			continue
		}

		if l.Role != "coach" && l.StatusCard != nil && IsStatusCard(text) {
			sender := notifier.Sender{Client: l.Client, ChatID: l.ChatID}
			ok, _, err := sender.SendTextChunks(ctx, l.StatusCard())
			l.Log(fmt.Sprintf("Answered @status (update %d): sent=%v.", updateID, err == nil && ok))
			continue
		}

		if l.Role != "coach" {
			if scope := StatusCommand(text); scope != "" {
				sender := notifier.Sender{Client: l.Client, ChatID: l.ChatID}
				sent := 0
				for _, report := range l.reportMessages(scope) {
					if ok, _, err := sender.SendTextChunks(ctx, report); err != nil || !ok {
						break
					}
					sent++
				}
				l.Log(fmt.Sprintf("Answered @%s command (update %d): %d message(s).", scope, updateID, sent))
				continue
			}
		}

		if err := l.Store.AppendMessage(strconv.Itoa(updateID), text, image, "human"); err == nil {
			written++
			if l.Role != "coach" {
				l.removeQuestionsAnsweredByText(text)
			}
		}
	}

	if seen != nil {
		next := SettledOffset(offset, seen, time.Now(), l.Hold())
		for id := range seen {
			if id <= next {
				delete(seen, id)
			}
		}
		l.saveSeen(seen)
		l.writeOffset(next)
		return written
	}
	l.writeOffset(NextOffset(offset, updates))
	return written
}

// NextOffset is the highest update_id in this batch, or stored when empty
// (Telegram may restart ids lower after a quiet week).
func NextOffset(stored int, updates []any) int {
	if len(updates) == 0 {
		return stored
	}
	best := 0
	for i, u := range updates {
		m, _ := u.(map[string]any)
		id := intOf(m["update_id"])
		if i == 0 || id > best {
			best = id
		}
	}
	return best
}

var statusCard = regexp.MustCompile(`(?i)^@status[\s?!.]*$`)

// IsStatusCard reports whether text is the @status command.
func IsStatusCard(text string) bool { return statusCard.MatchString(strings.TrimSpace(text)) }

var statusCommand = regexp.MustCompile(`(?i)^@(tasks|pending|completed)[\s?!.]*$`)

// StatusCommand returns tasks, pending or completed for a bare status
// command, else "".
func StatusCommand(text string) string {
	m := statusCommand.FindStringSubmatch(strings.TrimSpace(text))
	if m == nil {
		return ""
	}
	return strings.ToLower(m[1])
}

// reportMessages is a header plus one checklist-style message per task.
func (l Listener) reportMessages(scope string) []string {
	var doc *jsonx.Object
	if d, err := l.Store.Read(); err == nil {
		doc = d
	} else {
		doc = jsonx.NewObject()
	}
	return ReportMessages(doc, ReadFinished(filepath.Join(l.Layout.RuntimeDir(), "finished_tasks.json")), channel.Now().UTC().Format("2006-01-02"), scope)
}

// ReportMessages builds the @tasks/@pending/@completed answer.
func ReportMessages(doc *jsonx.Object, finished []any, today, scope string) []string {
	queue, _ := doc.Get("tasks")
	ts := tasks.Normalize(queue)
	var doneToday []*jsonx.Object
	for _, r := range finished {
		rec, ok := r.(*jsonx.Object)
		if !ok {
			continue
		}
		at := rec.String("completed_at")
		if at == "" {
			at = rec.String("ended_at")
		}
		if t, err := time.Parse(time.RFC3339, at); err == nil && t.UTC().Format("2006-01-02") == today {
			doneToday = append(doneToday, rec)
		}
	}
	var header string
	switch scope {
	case "pending":
		header = fmt.Sprintf("Pending tasks — %d in queue.", len(ts))
	case "completed":
		header = fmt.Sprintf("Completed today — %d task(s).", len(doneToday))
	default:
		header = fmt.Sprintf("Tasks report — %d in queue, %d completed today.", len(ts), len(doneToday))
	}
	out := []string{header}
	if scope != "completed" {
		for _, t := range ts {
			out = append(out, checklist.RenderLine(t.String("description"), t.String("status"), ""))
		}
	}
	if scope != "pending" {
		for _, rec := range doneToday {
			out = append(out, checklist.RenderLine(questions.Cast(get(rec, "description")), "completed", questions.Cast(get(rec, "result"))))
		}
	}
	return out
}

// ReadFinished reads the finished-tasks log; empty when missing or unparseable.
func ReadFinished(path string) []any {
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil
	}
	v, err := jsonx.Decode(raw)
	if err != nil {
		return nil
	}
	if list, ok := v.([]any); ok {
		return list
	}
	return nil
}

// handlePollAnswer turns a vote into "Q<id>: <key>  (<label>)" and removes
// the answered question.
func (l Listener) handlePollAnswer(pa map[string]any) bool {
	pollID := strOf(pa["poll_id"])
	options, _ := pa["option_ids"].([]any)
	if pollID == "" || len(options) == 0 {
		return false // vote retracted
	}
	_, ok := l.recordAnswer(pollID, intOf(options[0]), fmt.Sprintf("pollans-%s-%d", pollID, intOf(options[0])))
	return ok
}

// recordAnswer turns option idx of a sent question (poll or buttons, by its
// poll_state key) into "Q<id>: <key>  (<label>)", marks it answered and
// removes the question. It returns the answer text.
func (l Listener) recordAnswer(stateID string, idx int, msgID string) (string, bool) {
	statePath := filepath.Join(l.Layout.RuntimeDir(), "poll_state.json")
	state := notifier.LoadPollState(statePath)
	meta := state.Object(stateID)
	if meta == nil {
		return "", false
	}
	keys, labels := meta.Array("keys"), meta.Array("labels")
	if idx < 0 || idx >= len(keys) {
		return "", false
	}
	key := questions.Cast(keys[idx])
	label := ""
	if idx < len(labels) {
		label = questions.Cast(labels[idx])
	}
	qid := questions.Cast(get(meta, "question_id"))

	text := key
	if qid != "" {
		text = "Q" + qid + ": " + key
	}
	if label != "" {
		text += "  (" + label + ")"
	}
	err := l.Store.AppendMessage(msgID, text, "", "human")

	meta.Set("answered", true).Set("answer_key", key)
	if b, e := jsonx.Pretty(state); e == nil {
		os.WriteFile(statePath, append(b, '\n'), 0o644)
	}
	if err == nil && qid != "" {
		l.removeQuestion(qid)
	}
	answer := key
	if label != "" {
		answer += ") " + label
	}
	return answer, err == nil
}

// handleButton answers a tap on a question button: the owner's answer is
// recorded once, the tap is acknowledged, and the buttons are replaced by
// the answer. Taps on other machines' buttons are left to those machines.
func (l Listener) handleButton(ctx context.Context, updateID int, cq map[string]any) bool {
	cqID := strOf(cq["id"])
	ack := func(text string) {
		v := url.Values{"callback_query_id": {cqID}}
		if text != "" {
			v.Set("text", text)
		}
		l.Client.Call(ctx, "answerCallbackQuery", v, 15*time.Second)
	}
	from, _ := cq["from"].(map[string]any)
	if !l.allowed(from) {
		l.Log(fmt.Sprintf("Ignored button tap from %s (update %d).", describeUser(from), updateID))
		ack("")
		return false
	}
	token, idx, ok := notifier.ParseButton(strOf(cq["data"]))
	if !ok {
		ack("")
		return false
	}
	stateID := notifier.ButtonStateID(token)
	meta := notifier.LoadPollState(filepath.Join(l.Layout.RuntimeDir(), "poll_state.json")).Object(stateID)
	if meta == nil {
		if l.Machine == "" {
			ack("This question is no longer open.")
		}
		return false // another machine's question (it answers the tap)
	}
	if meta.Bool("answered") {
		ack("Already answered: " + meta.String("answer_key"))
		return false
	}
	answer, ok := l.recordAnswer(stateID, idx, fmt.Sprintf("btnans-%s-%d", token, idx))
	if !ok {
		ack("Could not record that answer.")
		return false
	}
	ack("Got it: " + answer)
	if msg, _ := cq["message"].(map[string]any); msg != nil {
		chat, _ := msg["chat"].(map[string]any)
		l.Client.Call(ctx, "editMessageText", url.Values{
			"chat_id":                  {strOf(chat["id"])},
			"message_id":               {strOf(msg["message_id"])},
			"text":                     {meta.String("text") + "\n\nAnswered: " + answer},
			"disable_web_page_preview": {"true"},
		}, 15*time.Second)
	}
	l.Log(fmt.Sprintf("Button answer (update %d): %s", updateID, answer))
	return true
}

// removeQuestion drops the first question with id qid (normalizing the list).
func (l Listener) removeQuestion(qid string) bool {
	removed := false
	l.Store.Mutate(func(doc *jsonx.Object) error {
		var kept []any
		for _, q := range questions.Normalize(get(doc, "questions_for_user")) {
			if !removed && questions.Cast(get(q, "id")) == qid {
				removed = true
				continue
			}
			kept = append(kept, q)
		}
		if removed {
			if kept == nil {
				kept = []any{}
			}
			doc.Set("questions_for_user", kept)
		}
		return nil
	})
	return removed
}

// removeQuestionsAnsweredByText resolves questions answered by a typed
// "Q<id>: <key>" for one of their option keys.
func (l Listener) removeQuestionsAnsweredByText(text string) int {
	doc, err := l.Store.Read()
	if err != nil {
		return 0
	}
	removed := 0
	for _, q := range questions.Normalize(get(doc, "questions_for_user")) {
		qid := questions.Cast(get(q, "id"))
		if qid == "" {
			continue
		}
		opts := notifier.QuestionOptions(q)
		if len(opts) == 0 {
			continue
		}
		re := regexp.MustCompile(`(?i)\bQ` + regexp.QuoteMeta(qid) + `\s*[:=.\-]?\s*([a-z0-9]+)\b`)
		m := re.FindStringSubmatch(text)
		if m == nil {
			continue
		}
		answer := strings.ToLower(m[1])
		match := false
		for _, o := range opts {
			if strings.ToLower(o.Key) == answer {
				match = true
				break
			}
		}
		if match && l.removeQuestion(qid) {
			removed++
		}
	}
	return removed
}

func (l Listener) coachAddressed(message map[string]any) bool {
	if l.CoachHandle == "" {
		return false
	}
	if text, ok := textOf(message); ok && text != "" && strings.Contains(strings.ToLower(text), l.CoachHandle) {
		return true
	}
	reply, _ := message["reply_to_message"].(map[string]any)
	from, _ := reply["from"].(map[string]any)
	if user, ok := from["username"].(string); ok && user != "" {
		return strings.ToLower(user) == strings.TrimPrefix(l.CoachHandle, "@")
	}
	return false
}

// extractImage downloads a photo or image document into the inbox and
// returns its path relative to the project root.
func (l Listener) extractImage(ctx context.Context, updateID int, message map[string]any) string {
	fileID, ext := "", "jpg"
	if photos, ok := message["photo"].([]any); ok && len(photos) > 0 {
		largest, _ := photos[len(photos)-1].(map[string]any)
		fileID, _ = largest["file_id"].(string)
	} else if doc, ok := message["document"].(map[string]any); ok && strings.HasPrefix(strOf(doc["mime_type"]), "image/") {
		fileID, _ = doc["file_id"].(string)
		if name := strOf(doc["file_name"]); strings.Contains(name, ".") {
			ext = strings.ToLower(strings.TrimPrefix(filepath.Ext(name), "."))
		}
	}
	if fileID == "" {
		return ""
	}
	filePath, ok := l.Client.FilePath(ctx, fileID)
	if !ok {
		l.Log(fmt.Sprintf("getFile failed for update %d.", updateID))
		return ""
	}
	if ext == "jpg" && strings.Contains(filePath, ".") {
		if e := strings.ToLower(strings.TrimPrefix(filepath.Ext(filePath), ".")); e != "" {
			ext = e
		}
	}
	name := fmt.Sprintf("%d.%s", updateID, ext)
	dest := filepath.Join(l.Layout.InboxDir(), name)
	if err := l.Client.Download(ctx, filePath, dest); err != nil {
		l.Log(fmt.Sprintf("Download failed for update %d.", updateID))
		return ""
	}
	l.Log(fmt.Sprintf("Downloaded image for update %d -> %s", updateID, dest))
	return l.Layout.Path("inbox/" + name)
}

func hasAudio(m map[string]any) bool {
	_, v := m["voice"]
	_, a := m["audio"]
	_, n := m["video_note"]
	return v || a || n
}

// extractVoice downloads a voice note and transcribes it with a local
// whisper.cpp; "" when unavailable or empty.
func (l Listener) extractVoice(ctx context.Context, updateID int, message map[string]any) (string, string) {
	fileID, ext := "", "oga"
	if v, ok := message["voice"].(map[string]any); ok && v["file_id"] != nil {
		fileID = strOf(v["file_id"])
	} else if a, ok := message["audio"].(map[string]any); ok && a["file_id"] != nil {
		fileID, ext = strOf(a["file_id"]), "mp3"
		if name := strOf(a["file_name"]); strings.Contains(name, ".") {
			if e := strings.ToLower(strings.TrimPrefix(filepath.Ext(name), ".")); e != "" {
				ext = e
			}
		}
	} else if vn, ok := message["video_note"].(map[string]any); ok && vn["file_id"] != nil {
		fileID, ext = strOf(vn["file_id"]), "mp4"
	}
	if fileID == "" {
		return "", ""
	}
	filePath, ok := l.Client.FilePath(ctx, fileID)
	if !ok {
		l.Log(fmt.Sprintf("getFile failed for voice update %d.", updateID))
		return "", ""
	}
	if strings.Contains(filePath, ".") {
		if e := strings.ToLower(strings.TrimPrefix(filepath.Ext(filePath), ".")); e != "" {
			ext = e
		}
	}
	dest := filepath.Join(l.Layout.InboxDir(), fmt.Sprintf("%d.%s", updateID, ext))
	if err := l.Client.Download(ctx, filePath, dest); err != nil {
		l.Log(fmt.Sprintf("Download failed for voice update %d.", updateID))
		return "", ""
	}
	l.Log(fmt.Sprintf("Downloaded voice for update %d -> %s", updateID, dest))
	saved := l.Layout.Path("inbox/" + filepath.Base(dest))
	transcript, err := l.transcribe(dest)
	if err != nil {
		l.Log(fmt.Sprintf("Transcription failed for voice update %d: %v", updateID, err))
		l.voiceHint(ctx)
		return "", saved
	}
	if transcript == "" {
		l.Log(fmt.Sprintf("Transcription empty for voice update %d.", updateID))
		return "", saved
	}
	l.Log(fmt.Sprintf("Transcribed voice update %d (%d chars).", updateID, len([]rune(transcript))))
	return transcript, saved
}

// voiceHint tells the owner (at most every 6 hours) that voice notes cannot
// be turned into text on this computer yet, and how to fix it.
func (l Listener) voiceHint(ctx context.Context) {
	path := filepath.Join(l.Layout.RuntimeDir(), "voice_hint.txt")
	if info, err := os.Stat(path); err == nil && time.Since(info.ModTime()) < StrangerAlertEvery {
		return
	}
	os.MkdirAll(filepath.Dir(path), 0o755)
	os.WriteFile(path, []byte(time.Now().UTC().Format(time.RFC3339)), 0o644)
	missing := voice.Find(l.Env, l.Layout.StateDir).Missing()
	why := "it failed"
	if len(missing) > 0 {
		why = "missing " + strings.Join(missing, ", ")
	}
	l.say(ctx, "I got your voice note but can't turn it into text on this computer yet ("+why+"). I passed the audio file to the agent. To fix it, run: tether voice")
}

var blankAudio = regexp.MustCompile(`(?i)^[\[(](blank_audio|silence)[\])]$`)

func (l Listener) transcribe(path string) (string, error) {
	tools := voice.Find(l.Env, l.Layout.StateDir)
	setting := func(key, def string) string {
		if v, ok := l.Env(key); ok && strings.TrimSpace(v) != "" {
			return strings.TrimSpace(v)
		}
		return def
	}
	threads, _ := strconv.Atoi(setting("TETHER_WHISPER_THREADS", "4"))
	text, err := tools.Transcribe(path, setting("TETHER_WHISPER_LANG", "auto"), threads)
	if err != nil {
		return "", err
	}
	if text == "" || blankAudio.MatchString(text) {
		return "", nil
	}
	return text, nil
}

// replyContext summarizes a quoted message (first 200 characters).
func replyContext(replied map[string]any) string {
	if text, ok := textOf(replied); ok && strings.TrimSpace(text) != "" {
		text = strings.TrimSpace(text)
		if r := []rune(text); len(r) > 200 {
			return string(r[:200]) + "…"
		}
		return text
	}
	switch {
	case replied["photo"] != nil:
		return "[image]"
	case hasAudio(replied):
		return "[voice note]"
	case replied["document"] != nil:
		return "[file]"
	}
	return ""
}

// textOf is the message text, else its caption.
func textOf(m map[string]any) (string, bool) {
	if t, ok := m["text"]; ok && t != nil {
		s, isStr := t.(string)
		return s, isStr
	}
	if c, ok := m["caption"]; ok && c != nil {
		s, isStr := c.(string)
		return s, isStr
	}
	return "", false
}

func (l Listener) readOffset() int {
	raw, err := os.ReadFile(l.OffsetFile)
	if err != nil {
		return 0
	}
	n, _ := strconv.Atoi(strings.TrimSpace(string(raw)))
	return n
}

func (l Listener) writeOffset(n int) {
	os.MkdirAll(filepath.Dir(l.OffsetFile), 0o775)
	os.WriteFile(l.OffsetFile, []byte(strconv.Itoa(n)), 0o644)
}

func intOf(v any) int {
	switch x := v.(type) {
	case float64:
		return int(x)
	case json.Number:
		n, _ := x.Int64()
		return int(n)
	case string:
		n, _ := strconv.Atoi(x)
		return n
	}
	return 0
}

// strOf renders a decoded JSON scalar as PHP's (string) would (ids are numbers).
func strOf(v any) string {
	switch x := v.(type) {
	case string:
		return x
	case float64:
		return strconv.FormatFloat(x, 'f', -1, 64)
	case bool:
		if x {
			return "1"
		}
	}
	return ""
}

func get(o *jsonx.Object, key string) any {
	v, _ := o.Get(key)
	return v
}

func isFile(p string) bool {
	st, err := os.Stat(p)
	return err == nil && st.Mode().IsRegular()
}

// textOrEmpty is the message text with this machine's tag removed.
func textOrEmpty(message map[string]any, route, machine string) string {
	text, _ := textOf(message)
	if route == RouteMine && machine != "" {
		text = stripTag(text, machine)
	}
	return text
}
