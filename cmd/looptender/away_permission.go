package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"slices"
	"strings"
	"time"

	"github.com/looptender/looptender/internal/away"
	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/permission"
	"github.com/looptender/looptender/internal/telegram"
)

const (
	awayPermissionPrefix  = "pa:"
	awayPermissionTimeout = 20 * time.Second
	awayBBAllowOnce       = "allow_once"
	awayBBDeny            = "deny"
	awayBBShowsPerCheck   = 5
)

var (
	awayPermissionBudget      = 30 * time.Second
	awayPermissionSendReserve = 10 * time.Second
)

var awayBBRun doctorRun = doctorExecLimit(256 << 10)

type bbApproval struct {
	ID        string `json:"id"`
	ThreadID  string `json:"threadId"`
	Status    string `json:"status"`
	Payload   json.RawMessage
	Kind      string
	Subject   string
	Command   string
	Decisions []string
}

func parseBBApproval(raw []byte) (bbApproval, bool) {
	var row struct {
		ID       string          `json:"id"`
		ThreadID string          `json:"threadId"`
		Status   string          `json:"status"`
		Payload  json.RawMessage `json:"payload"`
	}
	if json.Unmarshal(raw, &row) != nil || row.ID == "" || len(row.Payload) == 0 {
		return bbApproval{}, false
	}
	var p struct {
		Kind    string `json:"kind"`
		Subject struct {
			Kind    string `json:"kind"`
			Command string `json:"command"`
		} `json:"subject"`
		Decisions []string `json:"availableDecisions"`
	}
	if json.Unmarshal(row.Payload, &p) != nil || p.Kind != "approval" || p.Subject.Kind == "" {
		return bbApproval{}, false
	}
	var compact bytes.Buffer
	if json.Compact(&compact, row.Payload) != nil {
		return bbApproval{}, false
	}
	return bbApproval{ID: row.ID, ThreadID: row.ThreadID, Status: row.Status, Payload: compact.Bytes(), Kind: p.Kind, Subject: p.Subject.Kind, Command: p.Subject.Command, Decisions: p.Decisions}, true
}

func (a bbApproval) digest() string {
	sum := sha256.Sum256(a.Payload)
	return "sha256:" + hex.EncodeToString(sum[:])
}

func (a bbApproval) shown() bool {
	return a.Subject == "command" && permission.Shown(a.Command)
}

func (a bbApproval) allow() bool {
	return a.shown() && slices.Contains(a.Decisions, awayBBAllowOnce)
}

func awayBBCall(ctx context.Context, cli string, args ...string) ([]byte, error) {
	q, cancel := context.WithTimeout(ctx, awayPermissionTimeout)
	defer cancel()
	out, err := awayBBRun(q, cli, args, nil, "")
	if err == nil && q.Err() != nil {
		err = q.Err()
	}
	return out, err
}

func awayBBPending(ctx context.Context, cli, thread string, known map[string]bool) []bbApproval {
	raw, err := awayBBCall(ctx, cli, "thread", "interactions", "list", thread, "--json")
	if err != nil {
		return nil
	}
	var rows []struct {
		ID       string `json:"id"`
		ThreadID string `json:"threadId"`
		Status   string `json:"status"`
	}
	if json.Unmarshal(raw, &rows) != nil || len(rows) > 100 {
		return nil
	}
	var out []bbApproval
	shows := 0
	for _, row := range rows {
		if row.Status != "pending" || row.ThreadID != thread || known[row.ID] {
			continue
		}
		if shows >= awayBBShowsPerCheck {
			break
		}
		shows++
		if ctx.Err() != nil {
			break
		}
		if a, ok := awayBBShow(ctx, cli, thread, row.ID); ok && a.Status == "pending" {
			out = append(out, a)
		}
	}
	return out
}

func awayBBShow(ctx context.Context, cli, thread, id string) (bbApproval, bool) {
	raw, err := awayBBCall(ctx, cli, "thread", "interactions", "show", id, thread, "--json")
	if err != nil {
		return bbApproval{}, false
	}
	a, ok := parseBBApproval(raw)
	if !ok || a.ID != id || a.ThreadID != thread {
		return bbApproval{}, false
	}
	return a, true
}

func awayBBCLI(cfg *config.Config) (string, bool) {
	if cfg == nil || cfg.Loop.Adapter != "bb" || cfg.Loop.BB == nil || cfg.Loop.BB.Thread == "" {
		return "", false
	}
	cli, err := bbCLI(cfg, exec.LookPath)
	return cli, err == nil
}

func awayPermissionKind(subject string) string {
	switch subject {
	case "command":
		return "shell command"
	case "file_change":
		return "file change"
	case "permission_grant":
		return "permission"
	case "plan":
		return "plan"
	case "tool_use":
		return "tool"
	}
	return "step"
}

func awayPermissionMessage(r away.Record, a bbApproval, ref string) (string, *telegram.InlineKeyboardMarkup) {
	text := fmt.Sprintf("Away mode (%s): an agent asks permission\nKind: %s", awayLevelText(r), awayPermissionKind(a.Subject))
	if a.shown() {
		text += " · " + a.Command
	} else {
		text += ", not shown: it may carry a credential"
	}
	rows := [][]telegram.InlineKeyboardButton{}
	if a.allow() {
		text += "\nAllow may cover the rest of this agent's turn in BB."
		rows = append(rows, []telegram.InlineKeyboardButton{{Text: "Allow this turn", CallbackData: awayPermissionPrefix + ref + ":a"}})
	}
	last := []telegram.InlineKeyboardButton{}
	if slices.Contains(a.Decisions, awayBBDeny) {
		last = append(last, telegram.InlineKeyboardButton{Text: "Deny", CallbackData: awayPermissionPrefix + ref + ":d"})
	}
	rows = append(rows, append(last, telegram.InlineKeyboardButton{Text: "Leave waiting", CallbackData: awayPermissionPrefix + ref + ":w"}))
	return text, &telegram.InlineKeyboardMarkup{InlineKeyboard: rows}
}

func awayTelegramClient() (*telegram.Client, telegram.PairingRecord, bool) {
	dir, err := awayTelegramDir()
	if err != nil {
		return nil, telegram.PairingRecord{}, false
	}
	rec, ok, err := telegram.LoadPairing(dir)
	if err != nil || !ok || rec.AllowedChatID == 0 {
		return nil, telegram.PairingRecord{}, false
	}
	token, err := telegram.LoadToken(dir)
	if err != nil {
		return nil, telegram.PairingRecord{}, false
	}
	client, err := telegram.NewClient(telegram.ClientConfig{Token: token, BaseURL: strings.TrimSpace(os.Getenv(telegram.APIURLEnv))})
	if err != nil {
		return nil, telegram.PairingRecord{}, false
	}
	return client, rec, true
}

func awayPermissionTick(e env, cfg *config.Config) {
	cli, ok := awayBBCLI(cfg)
	if !ok {
		return
	}
	now := awayNow().UTC()
	dir, err := awayDir()
	if err != nil {
		return
	}
	r, err := away.Current(dir, now)
	if err != nil || r == nil || !r.Standing(now) {
		return
	}
	loops, err := awayLoops("")
	if err != nil || !awaySelfInScope(cfg, *r, loops) {
		return
	}
	client, rec, ok := awayTelegramClient()
	if !ok {
		return
	}
	thread := cfg.Loop.BB.Thread
	asked, err := away.Permissions(dir, r.ID)
	if err != nil {
		return
	}
	known := map[string]bool{}
	for _, p := range asked {
		if p.Thread == thread {
			known[p.Prompt] = true
		}
	}
	ctx, cancel := context.WithTimeout(e.ctx, awayPermissionBudget)
	defer cancel()
	for _, a := range awayBBPending(ctx, cli, thread, known) {
		if deadline, _ := ctx.Deadline(); time.Until(deadline) < awayPermissionSendReserve {
			return
		}
		details := a.Payload
		if len(details) > away.MaxPermissionDetails {
			details = details[:away.MaxPermissionDetails]
		}
		ask, fresh, err := away.AskPermission(dir, away.PermissionEntry{Absence: r.ID, Loop: cfg.Loop.Name, Thread: thread, Harness: away.HarnessBB, Prompt: a.ID, Kind: a.Subject, Class: 3, Shown: a.shown(), Allow: a.allow(), Details: a.digest()}, details, now)
		if errors.Is(err, away.ErrPermissionCap) {
			return
		}
		if err != nil {
			e.errf("warning: a permission prompt was not recorded: %v", err)
			continue
		}
		if !fresh {
			continue
		}
		text, keyboard := awayPermissionMessage(*r, a, ask.Ref)
		if _, err := client.SendMessage(ctx, telegram.SendMessageRequest{ChatID: rec.AllowedChatID, Text: text, ReplyMarkup: keyboard, LinkPreviewOptions: &telegram.LinkPreviewOptions{IsDisabled: true}}); err != nil {
			e.errf("warning: Telegram did not accept a permission prompt notice: %v", err)
		}
	}
}

func telegramPermissionAnswer(ctx context.Context, registryDir, data string) (string, string) {
	ref, act, ok := strings.Cut(strings.TrimPrefix(data, awayPermissionPrefix), ":")
	if !ok || !strings.HasPrefix(data, awayPermissionPrefix) || !slices.Contains([]string{"a", "d", "w"}, act) {
		return "Unsupported.", ""
	}
	if !awayByPerson() {
		return "Refused.", "Refused: this poller runs inside an agent's session, so it answers no permission prompt. Nothing was answered."
	}
	if act == "w" {
		return "Left waiting.", ""
	}
	now := awayNow().UTC()
	dir, err := awayDir()
	if err != nil {
		return "Not answered.", "The away state could not be reached. Nothing was answered."
	}
	r, err := away.Current(dir, now)
	if err != nil || r == nil || !r.Standing(now) {
		return "Not answered.", "Away mode has ended, so this answers nothing. Answer it in BB."
	}
	asked, state, err := away.FindPermission(dir, r.ID, ref)
	switch {
	case errors.Is(err, away.ErrPermissionUnknown):
		return "Not answered.", "This prompt is not part of the current absence. Nothing was answered."
	case err != nil:
		return "Not answered.", "The permission records could not be read. Nothing was answered."
	case state != "":
		return "Already answered.", "This prompt was already answered from here, or its outcome is unknown. Nothing was sent again."
	}
	loops, err := awayLoops(registryDir)
	if err != nil {
		return "Not answered.", "The loop list could not be read. Nothing was answered."
	}
	var ref0 *awayLoopRef
	for i, l := range loops {
		if l.entry.Loop == asked.Loop && l.cfg != nil && l.cfg.Loop.BB != nil && l.cfg.Loop.BB.Thread == asked.Thread {
			ref0 = &loops[i]
		}
	}
	if ref0 == nil {
		return "Not answered.", "That loop no longer runs on the thread that asked. Nothing was answered."
	}
	cli, ok := awayBBCLI(ref0.cfg)
	if !ok || !r.InScope(ref0.key, asked.Loop) {
		return "Not answered.", "That loop is no longer one this absence covers. Nothing was answered."
	}
	a, ok := awayBBShow(ctx, cli, asked.Thread, asked.Prompt)
	if !ok || a.Status != "pending" || a.digest() != asked.Details {
		return "Not answered.", "That prompt is no longer waiting, or it changed. Nothing was answered."
	}
	if act == "d" && !slices.Contains(a.Decisions, awayBBDeny) {
		return "Not offered.", "Deny is not offered for this prompt. Answer it in BB."
	}
	answer, args := away.AnswerDeny, []string{"thread", "interactions", "deny", asked.Prompt, asked.Thread, "--json"}
	if act == "a" {
		if !asked.Allow {
			return "Not offered.", "Allow is not offered for this prompt. Deny it, or answer it in BB."
		}
		answer, args = away.AnswerAllowTurn, []string{"thread", "interactions", "approve", asked.Prompt, asked.Thread, "--json"}
	}
	claim, err := away.ClaimPermission(dir, r.ID, ref, answer, now)
	if errors.Is(err, away.ErrPermissionAnswered) {
		return "Already answered.", "This prompt was already answered from here. Nothing was sent again."
	}
	if err != nil {
		return "Not answered.", "The answer could not be recorded, so it was not sent. Nothing was answered."
	}
	_, runErr := awayBBCall(ctx, cli, args...)
	if err := away.SettlePermission(dir, claim, runErr == nil, awayNow().UTC()); err != nil {
		runErr = errors.Join(runErr, err)
	}
	switch {
	case runErr != nil:
		return "Outcome unknown.", "It could not be told whether BB took the answer. The prompt is left to you in BB, and the answer will not be sent again."
	case answer == away.AnswerDeny:
		return "Denied.", "Denied."
	}
	return "Allowed.", "Allowed for this turn."
}
