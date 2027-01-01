package cron

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/KaiserWerk/Tiny-Build-Server/internal/logging"
)

type captureLogger struct {
	logging.ILogger
	mu   sync.Mutex
	logs []string
}

func (l *captureLogger) Trace(args ...any) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.logs = append(l.logs, fmt.Sprint(args...))
}

func (l *captureLogger) Tracef(format string, args ...any) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.logs = append(l.logs, fmt.Sprintf(format, args...))
}

func (l *captureLogger) snapshot() []string {
	l.mu.Lock()
	defer l.mu.Unlock()
	out := make([]string, len(l.logs))
	copy(out, l.logs)
	return out
}

func (l *captureLogger) waitForLog(t *testing.T, substr string) {
	t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		for _, entry := range l.snapshot() {
			if strings.Contains(entry, substr) {
				return
			}
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatalf("timed out waiting for log containing %q; got logs: %v", substr, l.snapshot())
}

func TestNew(t *testing.T) {
	logger := &captureLogger{}
	c := New(logger)
	if c == nil {
		t.Fatal("New() returned nil")
	}
	if c.fDaily == nil || len(c.fDaily) != 0 {
		t.Errorf("fDaily = %v, want empty non-nil slice", c.fDaily)
	}
	if c.f4Hour == nil || len(c.f4Hour) != 0 {
		t.Errorf("f4Hour = %v, want empty non-nil slice", c.f4Hour)
	}
	if c.ctx == nil || c.cf == nil {
		t.Error("expected non-nil ctx and cancel func")
	}
	if c.logger != logger {
		t.Error("logger was not stored")
	}
}

func TestCron_AddJobs(t *testing.T) {
	c := New(&captureLogger{})
	j1 := NewJob("first", true, nil)
	j2 := NewJob("second", false, nil)

	c.AddDaily(j1)
	c.AddDaily(j2)
	if len(c.fDaily) != 2 || c.fDaily[0].Name != "first" || c.fDaily[1].Name != "second" {
		t.Errorf("unexpected fDaily slice: %+v", c.fDaily)
	}

	c.Add4Hourly(j1)
	if len(c.f4Hour) != 1 || c.f4Hour[0].Name != "first" {
		t.Errorf("unexpected f4Hour slice: %+v", c.f4Hour)
	}
}

func TestCron_RunJobs(t *testing.T) {
	tests := []struct {
		name     string
		daily    bool
		empty    bool
		wantLogs []string
	}{
		{
			name:     "daily empty queue",
			daily:    true,
			empty:    true,
			wantLogs: []string{"no jobs queued"},
		},
		{
			name:     "4-hour empty queue",
			daily:    false,
			empty:    true,
			wantLogs: []string{"no jobs queued"},
		},
		{
			name:  "daily runs enabled jobs and skips disabled",
			daily: true,
			wantLogs: []string{
				"job 'ok-job' started",
				"job 'ok-job' ran successfully",
				"job 'fail-job' started",
				"job 'fail-job' failed: boom",
				"job 'disabled-job' is not Enabled, skipping",
			},
		},
		{
			name:  "4-hour runs enabled jobs and skips disabled",
			daily: false,
			wantLogs: []string{
				"job 'ok-job' started",
				"job 'ok-job' ran successfully",
				"job 'fail-job' started",
				"job 'fail-job' failed: boom",
				"job 'disabled-job' is not Enabled, skipping",
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			logger := &captureLogger{}
			c := New(logger)

			var okRan, failRan, disabledRan atomic.Int32
			if !tt.empty {
				add := c.Add4Hourly
				if tt.daily {
					add = c.AddDaily
				}
				add(NewJob("ok-job", true, func() error {
					okRan.Add(1)
					return nil
				}))
				add(NewJob("fail-job", true, func() error {
					failRan.Add(1)
					return errors.New("boom")
				}))
				add(NewJob("disabled-job", false, func() error {
					disabledRan.Add(1)
					return nil
				}))
			}

			if tt.daily {
				c.runDailyJobs()
			} else {
				c.run4HourJobs()
			}

			for _, substr := range tt.wantLogs {
				logger.waitForLog(t, substr)
			}

			if !tt.empty {
				if okRan.Load() != 1 {
					t.Errorf("ok-job ran %d times, want 1", okRan.Load())
				}
				if failRan.Load() != 1 {
					t.Errorf("fail-job ran %d times, want 1", failRan.Load())
				}
				if disabledRan.Load() != 0 {
					t.Errorf("disabled-job ran %d times, want 0", disabledRan.Load())
				}
			}
		})
	}
}

func TestCron_RunAndStop(t *testing.T) {
	logger := &captureLogger{}
	c := New(logger)
	c.AddDaily(NewJob("d", true, func() error { return nil }))
	c.Add4Hourly(NewJob("h", true, func() error { return nil }))

	c.Run()
	logger.waitForLog(t, "starting up 2 cronjob(s)")

	c.Stop()
	logger.waitForLog(t, "stopping all cronjobs")

	select {
	case <-c.ctx.Done():
	case <-time.After(time.Second):
		t.Fatal("expected cron context to be canceled after Stop()")
	}
}

func TestCron_runLoop(t *testing.T) {
	logger := &captureLogger{}
	c := New(logger)

	var dailyCount, fourHourCount atomic.Int32
	dailyCh := make(chan struct{}, 1)
	fhCh := make(chan struct{}, 1)

	c.AddDaily(NewJob("daily", true, func() error {
		if dailyCount.Add(1) == 1 {
			dailyCh <- struct{}{}
		}
		return nil
	}))
	c.Add4Hourly(NewJob("4h", true, func() error {
		if fourHourCount.Add(1) == 1 {
			fhCh <- struct{}{}
		}
		return nil
	}))

	ctx, cancel := context.WithCancel(context.Background())
	dailyTicker := time.NewTicker(10 * time.Millisecond)
	defer dailyTicker.Stop()
	fhTicker := time.NewTicker(10 * time.Millisecond)
	defer fhTicker.Stop()

	done := make(chan struct{})
	go func() {
		defer close(done)
		c.run(ctx, dailyTicker, fhTicker)
	}()

	select {
	case <-dailyCh:
	case <-time.After(2 * time.Second):
		cancel()
		t.Fatal("timed out waiting for daily job to execute")
	}

	select {
	case <-fhCh:
	case <-time.After(2 * time.Second):
		cancel()
		t.Fatal("timed out waiting for 4-hour job to execute")
	}

	cancel()
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for run loop to exit on context cancel")
	}
}
