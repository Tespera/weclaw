package warmup

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"weclaw/config"
)

func shanghai(t *testing.T) *time.Location {
	t.Helper()
	loc, err := time.LoadLocation("Asia/Shanghai")
	if err != nil {
		t.Fatal(err)
	}
	return loc
}

func boolp(b bool) *bool { return &b }

func TestFromConfig(t *testing.T) {
	if _, ok, _ := FromConfig(&config.Config{}); ok {
		t.Fatal("no warmup section should mean off")
	}
	if _, ok, _ := FromConfig(&config.Config{Warmup: &config.WarmupConfig{Enabled: boolp(false), Times: []string{"09:00"}}}); ok {
		t.Fatal("enabled=false should mean off")
	}

	s, ok, warns := FromConfig(&config.Config{Warmup: &config.WarmupConfig{Times: []string{"14:00", "9:00", "09:00", "25:00", "x"}}})
	if !ok {
		t.Fatal("want on")
	}
	if !slices.Equal(s.Times, []int{9 * 60, 14 * 60}) {
		t.Fatalf("times = %v", s.Times)
	}
	if s.Model != "haiku" || s.Location.String() != "Asia/Shanghai" || s.Command != "" {
		t.Fatalf("defaults wrong: %+v", s)
	}
	if len(warns) != 2 {
		t.Fatalf("want 2 warnings for the bad times, got %v", warns)
	}

	s, _, _ = FromConfig(&config.Config{
		Reminder: &config.ReminderConfig{Timezone: "Europe/Oslo"},
		Warmup:   &config.WarmupConfig{Times: []string{"09:00"}},
	})
	if s.Location.String() != "Europe/Oslo" {
		t.Fatalf("timezone should fall back to reminder.timezone, got %s", s.Location)
	}

	if _, ok, warns := FromConfig(&config.Config{Warmup: &config.WarmupConfig{Times: []string{"nope"}}}); ok || len(warns) == 0 {
		t.Fatalf("all-invalid times: ok=%v warns=%v", ok, warns)
	}
}

func TestDueSlot(t *testing.T) {
	loc := shanghai(t)
	s := Schedule{Times: []int{9 * 60}, Location: loc}
	at := func(d, h, m int) time.Time { return time.Date(2026, 12, d, h, m, 0, 0, loc) }

	cases := []struct {
		name      string
		now, last time.Time
		want      bool
	}{
		{"before", at(8, 8, 59), time.Time{}, false},
		{"on time", at(8, 9, 0), time.Time{}, true},
		{"late within grace", at(8, 9, 29), time.Time{}, true},
		{"past grace", at(8, 9, 30), time.Time{}, false},
		{"already done today", at(8, 9, 10), at(8, 9, 0), false},
		{"done yesterday", at(8, 9, 0), at(7, 9, 0), true},
	}
	for _, c := range cases {
		if _, got := s.DueSlot(c.now, c.last); got != c.want {
			t.Errorf("%s: due=%v, want %v", c.name, got, c.want)
		}
	}

	// A slot just before midnight is still due just after it.
	late := Schedule{Times: []int{23*60 + 50}, Location: loc}
	slot, ok := late.DueSlot(at(9, 0, 5), time.Time{})
	if !ok || !slot.Equal(at(8, 23, 50)) {
		t.Fatalf("midnight crossing: slot=%v ok=%v", slot, ok)
	}
}

type fakeClock struct{ t time.Time }

func (c *fakeClock) now() time.Time { return c.t }

func newTestRunner(t *testing.T, cfg *config.Config, clock *fakeClock, ping func() error) (*Runner, *int) {
	t.Helper()
	calls := 0
	r := &Runner{
		Load: func() (*config.Config, error) { return cfg, nil },
		Ping: func(ctx context.Context, command, model string) (Result, error) {
			calls++
			if command != "/bin/claude" || model != "haiku" {
				t.Errorf("Ping(%q, %q)", command, model)
			}
			return Result{}, ping()
		},
		Lookup:    func(string) (string, error) { return "/bin/claude", nil },
		StatePath: filepath.Join(t.TempDir(), "warmup.json"),
		Now:       clock.now,
	}
	return r, &calls
}

func TestRunnerFiresOncePerSlot(t *testing.T) {
	loc := shanghai(t)
	cfg := &config.Config{Warmup: &config.WarmupConfig{Times: []string{"09:00"}}}
	clock := &fakeClock{time.Date(2026, 12, 8, 8, 59, 0, 0, loc)}
	r, calls := newTestRunner(t, cfg, clock, func() error { return nil })
	ctx := context.Background()

	r.Tick(ctx)
	clock.t = clock.t.Add(time.Minute)
	r.Tick(ctx)
	clock.t = clock.t.Add(time.Minute)
	r.Tick(ctx)
	if *calls != 1 {
		t.Fatalf("calls = %d, want 1", *calls)
	}

	// A restarted bridge reads the saved state and does not call again.
	r2, calls2 := newTestRunner(t, cfg, clock, func() error { return nil })
	r2.StatePath = r.StatePath
	r2.loadState()
	r2.Tick(ctx)
	if *calls2 != 0 {
		t.Fatalf("restarted runner called again")
	}
}

func TestRunnerRetriesAfterFailure(t *testing.T) {
	loc := shanghai(t)
	cfg := &config.Config{Warmup: &config.WarmupConfig{Times: []string{"09:00"}}}
	clock := &fakeClock{time.Date(2026, 12, 8, 9, 0, 0, 0, loc)}
	fail := true
	r, calls := newTestRunner(t, cfg, clock, func() error {
		if fail {
			return errors.New("network down")
		}
		return nil
	})
	ctx := context.Background()

	r.Tick(ctx)
	clock.t = clock.t.Add(time.Minute)
	r.Tick(ctx) // still backing off
	if *calls != 1 {
		t.Fatalf("calls during backoff = %d, want 1", *calls)
	}
	fail = false
	clock.t = clock.t.Add(4 * time.Minute)
	r.Tick(ctx)
	if *calls != 2 {
		t.Fatalf("calls after backoff = %d, want 2", *calls)
	}
	if _, err := os.Stat(r.StatePath); err != nil {
		t.Fatalf("state not saved after success: %v", err)
	}
}

func TestRunnerPicksUpConfigEdits(t *testing.T) {
	loc := shanghai(t)
	cfg := &config.Config{}
	clock := &fakeClock{time.Date(2026, 12, 8, 9, 0, 0, 0, loc)}
	r, calls := newTestRunner(t, cfg, clock, func() error { return nil })
	ctx := context.Background()

	r.Tick(ctx)
	if *calls != 0 {
		t.Fatal("called with warmup off")
	}
	cfg.Warmup = &config.WarmupConfig{Times: []string{"09:00"}}
	clock.t = clock.t.Add(time.Minute)
	r.Tick(ctx)
	if *calls != 1 {
		t.Fatalf("edit not picked up: calls = %d", *calls)
	}
}

func TestArgsTurnEverythingOff(t *testing.T) {
	args := strings.Join(Args("haiku"), "\x00")
	for _, want := range []string{"-p\x00Hi", "--safe-mode", "--model\x00haiku", "--tools\x00\x00", "--no-session-persistence", "--system-prompt"} {
		if !strings.Contains(args, want) {
			t.Errorf("args missing %q: %q", want, Args("haiku"))
		}
	}
}

func TestCallEnvDropsAPIKeys(t *testing.T) {
	got := callEnv([]string{"HOME=/h", "ANTHROPIC_API_KEY=sk", "ANTHROPIC_AUTH_TOKEN=t", "CLAUDECODE=1", "TZ=UTC"})
	if !slices.Equal(got, []string{"HOME=/h", "TZ=UTC"}) {
		t.Fatalf("callEnv = %v", got)
	}
}

func fakeCLI(t *testing.T, output string, exit int) string {
	t.Helper()
	dir := t.TempDir()
	path := filepath.Join(dir, "claude")
	script := "#!/bin/sh\necho \"$@\" > \"$0.args\"\ncat <<'EOF'\n" + output + "\nEOF\nexit " + string(rune('0'+exit)) + "\n"
	if err := os.WriteFile(path, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestPingParsesResult(t *testing.T) {
	cli := fakeCLI(t, `{"is_error":false,"result":"Hello","total_cost_usd":0.0002,"usage":{"input_tokens":2,"cache_creation_input_tokens":770,"output_tokens":5},"modelUsage":{"claude-haiku-5-5":{}}}`, 0)
	res, err := Ping(context.Background(), cli, "haiku")
	if err != nil {
		t.Fatal(err)
	}
	if got := res.Summary(); !strings.Contains(got, "claude-haiku-5-5") || !strings.Contains(got, "772 input") {
		t.Fatalf("summary = %q", got)
	}
	args, _ := os.ReadFile(cli + ".args")
	if !strings.Contains(string(args), "--safe-mode") {
		t.Fatalf("CLI got args %q", args)
	}
}

func TestPingReportsError(t *testing.T) {
	cli := fakeCLI(t, `{"is_error":true,"result":"Claude AI usage limit reached"}`, 1)
	if _, err := Ping(context.Background(), cli, "haiku"); err == nil || !strings.Contains(err.Error(), "usage limit") {
		t.Fatalf("err = %v", err)
	}
	cli = fakeCLI(t, `error: unknown option '--safe-mode'`, 1)
	if _, err := Ping(context.Background(), cli, "haiku"); err == nil {
		t.Fatal("want error for non-JSON output")
	}
}

// WECLAW_WARMUP_E2E=1 go test ./warmup -run TestPingE2E -v
// calls the real Claude Code CLI once with the warmup arguments.
func TestPingE2E(t *testing.T) {
	if os.Getenv("WECLAW_WARMUP_E2E") != "1" {
		t.Skip("set WECLAW_WARMUP_E2E=1 to call the real claude CLI")
	}
	cli, err := config.LookPath("claude")
	if err != nil {
		t.Fatal(err)
	}
	res, err := Ping(context.Background(), cli, "haiku")
	if err != nil {
		t.Fatal(err)
	}
	t.Log(res.Summary())
	if in := res.Usage.InputTokens + res.Usage.CacheCreationTokens + res.Usage.CacheReadTokens; in > 3000 {
		t.Fatalf("warmup sent %d input tokens; customizations are leaking in", in)
	}
}
