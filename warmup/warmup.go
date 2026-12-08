// Package warmup starts the Claude subscription's 5-hour usage window at
// chosen times of day by sending a one-word prompt to a small model through
// the Claude Code CLI, with every customization (CLAUDE.md, plugins, skills,
// hooks, MCP servers, built-in tools) switched off so the call costs a few
// hundred tokens instead of a full session's context.
package warmup

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"weclaw/config"
)

const (
	// Grace is how late a slot may still fire (the Mac was asleep, the bridge
	// was restarting). Later than this the call would push the window's reset
	// noticeably past the planned time, so the slot is skipped instead.
	Grace = 30 * time.Minute

	checkEvery   = time.Minute
	retryAfter   = 5 * time.Minute
	callTimeout  = 2 * time.Minute
	defaultModel = "haiku"
	defaultTZ    = "Asia/Shanghai"
	prompt       = "Hi"
	systemPrompt = "Reply with one word."
)

// Schedule is the validated runtime form of config.WarmupConfig.
type Schedule struct {
	Times    []int // minutes after local midnight, sorted, unique
	Location *time.Location
	Model    string
	Command  string // "" = look up "claude"
}

// FromConfig validates the warmup section. ok is false when warmup is off or
// no usable time is left; warnings describe anything that was ignored.
func FromConfig(cfg *config.Config) (s Schedule, ok bool, warnings []string) {
	if cfg == nil || cfg.Warmup == nil {
		return s, false, nil
	}
	w := cfg.Warmup
	if w.Enabled != nil && !*w.Enabled {
		return s, false, nil
	}

	tz := w.Timezone
	if tz == "" && cfg.Reminder != nil {
		tz = cfg.Reminder.Timezone
	}
	if tz == "" {
		tz = defaultTZ
	}
	loc, err := time.LoadLocation(tz)
	if err != nil {
		warnings = append(warnings, fmt.Sprintf("timezone %q: %v; using %s", tz, err, defaultTZ))
		if loc, err = time.LoadLocation(defaultTZ); err != nil {
			loc = time.FixedZone("CST", 8*3600)
		}
	}
	s.Location = loc

	seen := map[int]bool{}
	for _, t := range w.Times {
		m, err := parseClock(t)
		if err != nil {
			warnings = append(warnings, err.Error())
			continue
		}
		if !seen[m] {
			seen[m] = true
			s.Times = append(s.Times, m)
		}
	}
	sort.Ints(s.Times)
	if len(s.Times) == 0 {
		warnings = append(warnings, `no valid "times"; warmup is off`)
		return s, false, warnings
	}

	s.Model = strings.TrimSpace(w.Model)
	if s.Model == "" {
		s.Model = defaultModel
	}
	s.Command = strings.TrimSpace(w.Command)
	return s, true, warnings
}

func parseClock(v string) (int, error) {
	t, err := time.Parse("15:04", strings.TrimSpace(v))
	if err != nil {
		return 0, fmt.Errorf("time %q is not HH:MM; ignored", v)
	}
	return t.Hour()*60 + t.Minute(), nil
}

// String describes the schedule for the log.
func (s Schedule) String() string {
	ts := make([]string, len(s.Times))
	for i, m := range s.Times {
		ts[i] = fmt.Sprintf("%02d:%02d", m/60, m%60)
	}
	return fmt.Sprintf("daily at %s %s, model %s", strings.Join(ts, ", "), s.Location, s.Model)
}

// DueSlot returns the scheduled time that should fire at now: it has passed,
// is less than Grace ago, and no call has succeeded since it.
func (s Schedule) DueSlot(now, lastSuccess time.Time) (time.Time, bool) {
	ln := now.In(s.Location)
	for _, dayOffset := range []int{0, -1} { // yesterday covers slots just before midnight
		for _, m := range s.Times {
			slot := time.Date(ln.Year(), ln.Month(), ln.Day()+dayOffset, m/60, m%60, 0, 0, s.Location)
			if !now.Before(slot) && now.Before(slot.Add(Grace)) && lastSuccess.Before(slot) {
				return slot, true
			}
		}
	}
	return time.Time{}, false
}

// Args is the Claude Code command line for the warmup call: one turn, no
// customizations (--safe-mode), no tools, a one-line system prompt, nothing
// saved to the session history.
func Args(model string) []string {
	return []string{
		"-p", prompt,
		"--safe-mode",
		"--model", model,
		"--tools", "",
		"--system-prompt", systemPrompt,
		"--no-session-persistence",
		"--output-format", "json",
	}
}

// Result is the part of `claude -p --output-format json` the log needs.
type Result struct {
	IsError bool    `json:"is_error"`
	Text    string  `json:"result"`
	CostUSD float64 `json:"total_cost_usd"`
	Usage   struct {
		InputTokens         int `json:"input_tokens"`
		CacheCreationTokens int `json:"cache_creation_input_tokens"`
		CacheReadTokens     int `json:"cache_read_input_tokens"`
		OutputTokens        int `json:"output_tokens"`
	} `json:"usage"`
	ModelUsage map[string]json.RawMessage `json:"modelUsage"`
}

// Summary is a one-line description of a successful call.
func (r Result) Summary() string {
	models := make([]string, 0, len(r.ModelUsage))
	for m := range r.ModelUsage {
		models = append(models, m)
	}
	sort.Strings(models)
	in := r.Usage.InputTokens + r.Usage.CacheCreationTokens + r.Usage.CacheReadTokens
	return fmt.Sprintf("model %s, %d input / %d output tokens, $%.5f, reply %q",
		strings.Join(models, ","), in, r.Usage.OutputTokens, r.CostUSD, truncate(r.Text, 40))
}

func truncate(s string, n int) string {
	s = strings.TrimSpace(s)
	if r := []rune(s); len(r) > n {
		return string(r[:n]) + "…"
	}
	return s
}

// Ping runs the warmup call once.
func Ping(ctx context.Context, command, model string) (Result, error) {
	ctx, cancel := context.WithTimeout(ctx, callTimeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, command, Args(model)...)
	cmd.Dir = os.TempDir() // no project CLAUDE.md or git status nearby
	cmd.Env = callEnv(os.Environ())
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	out, runErr := cmd.Output()

	var res Result
	if err := json.Unmarshal(bytes.TrimSpace(out), &res); err != nil {
		msg := strings.TrimSpace(stderr.String())
		if msg == "" {
			msg = truncate(string(out), 200)
		}
		if runErr != nil {
			return res, fmt.Errorf("%v: %s", runErr, msg)
		}
		return res, fmt.Errorf("unreadable output: %s", msg)
	}
	if res.IsError {
		return res, errors.New(truncate(res.Text, 200))
	}
	if runErr != nil {
		return res, fmt.Errorf("%v: %s", runErr, truncate(stderr.String(), 200))
	}
	return res, nil
}

// callEnv drops variables that would make the call bill an API key instead
// of the subscription, or make Claude Code think it is nested in a session.
func callEnv(env []string) []string {
	drop := map[string]bool{"ANTHROPIC_API_KEY": true, "ANTHROPIC_AUTH_TOKEN": true, "CLAUDECODE": true}
	out := make([]string, 0, len(env))
	for _, kv := range env {
		k, _, _ := strings.Cut(kv, "=")
		if !drop[k] {
			out = append(out, kv)
		}
	}
	return out
}

// Runner checks the schedule every minute, re-reading the config each time.
type Runner struct {
	Load      func() (*config.Config, error)
	Ping      func(ctx context.Context, command, model string) (Result, error)
	Lookup    func(binary string) (string, error)
	StatePath string
	Now       func() time.Time

	last     time.Time // last successful call
	nextTry  time.Time // after a failure, wait until then
	lastNote string    // dedupes schedule/config log lines
}

// NewRunner wires the real config, CLI and state file under dir.
func NewRunner(dir string) *Runner {
	return &Runner{
		Load:      config.Load,
		Ping:      Ping,
		Lookup:    config.LookPath,
		StatePath: filepath.Join(dir, "warmup.json"),
		Now:       time.Now,
	}
}

type stateFile struct {
	LastSuccess time.Time `json:"last_success"`
}

func (r *Runner) loadState() {
	data, err := os.ReadFile(r.StatePath)
	if err != nil {
		return
	}
	var st stateFile
	if json.Unmarshal(data, &st) == nil {
		r.last = st.LastSuccess
	}
}

func (r *Runner) saveState() {
	data, _ := json.Marshal(stateFile{LastSuccess: r.last})
	if err := os.MkdirAll(filepath.Dir(r.StatePath), 0o700); err == nil {
		tmp := r.StatePath + ".tmp"
		if err = os.WriteFile(tmp, data, 0o600); err == nil {
			err = os.Rename(tmp, r.StatePath)
		}
		if err == nil {
			return
		}
	}
	log.Printf("[warmup] could not save state to %s", r.StatePath)
}

// note logs msg only when it differs from the previous note.
func (r *Runner) note(msg string) {
	if msg != r.lastNote {
		r.lastNote = msg
		log.Printf("[warmup] %s", msg)
	}
}

// Run blocks until ctx is done.
func (r *Runner) Run(ctx context.Context) {
	r.loadState()
	ticker := time.NewTicker(checkEvery)
	defer ticker.Stop()
	for {
		r.Tick(ctx)
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}

// Tick does one schedule check and, if a slot is due, the call.
func (r *Runner) Tick(ctx context.Context) {
	cfg, err := r.Load()
	if err != nil {
		r.note(fmt.Sprintf("config unreadable, keeping quiet until it is fixed: %v", err))
		return
	}
	s, ok, warnings := FromConfig(cfg)
	status := "off"
	if ok {
		status = s.String()
	}
	if len(warnings) > 0 {
		status += " (" + strings.Join(warnings, "; ") + ")"
	}
	r.note(status)
	if !ok {
		return
	}

	now := r.Now()
	slot, due := s.DueSlot(now, r.last)
	if !due || now.Before(r.nextTry) {
		return
	}
	command := s.Command
	if command == "" {
		if command, err = r.Lookup("claude"); err != nil {
			log.Printf("[warmup] %s slot: claude CLI not found (set warmup.command); retrying in %s", slot.Format("15:04"), retryAfter)
			r.nextTry = now.Add(retryAfter)
			return
		}
	}
	res, err := r.Ping(ctx, command, s.Model)
	if err != nil {
		log.Printf("[warmup] %s slot failed: %v; retrying in %s", slot.Format("15:04"), err, retryAfter)
		r.nextTry = now.Add(retryAfter)
		return
	}
	r.last = now
	r.nextTry = time.Time{}
	r.saveState()
	log.Printf("[warmup] %s slot done: %s", slot.Format("15:04"), res.Summary())
}
