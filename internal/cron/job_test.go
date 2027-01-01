package cron

import (
	"errors"
	"sync"
	"testing"
)

func TestNewJob(t *testing.T) {
	sentinel := errors.New("job failed")
	tests := []struct {
		name    string
		jobName string
		enabled bool
		work    func() error
		wantErr error
	}{
		{
			name:    "enabled job succeeding",
			jobName: "cleanup",
			enabled: true,
			work:    func() error { return nil },
		},
		{
			name:    "disabled job returning error",
			jobName: "backup",
			enabled: false,
			work:    func() error { return sentinel },
			wantErr: sentinel,
		},
		{
			name:    "empty name with nil work",
			jobName: "",
			enabled: true,
			work:    nil,
		},
	}

	var prevID uint32
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			j := NewJob(tt.jobName, tt.enabled, tt.work)
			if j.ID() == 0 {
				t.Errorf("ID() = 0, want positive value")
			}
			if prevID != 0 && j.ID() <= prevID {
				t.Errorf("ID() = %d, want greater than previous %d", j.ID(), prevID)
			}
			prevID = j.ID()

			if j.Name != tt.jobName {
				t.Errorf("Name = %q, want %q", j.Name, tt.jobName)
			}
			if j.Enabled != tt.enabled {
				t.Errorf("Enabled = %v, want %v", j.Enabled, tt.enabled)
			}
			if tt.work != nil {
				if err := j.Work(); !errors.Is(err, tt.wantErr) {
					t.Errorf("Work() error = %v, want %v", err, tt.wantErr)
				}
			} else if j.Work != nil {
				t.Errorf("Work = non-nil, want nil")
			}
		})
	}
}

func TestNewJob_ConcurrentUniqueIDs(t *testing.T) {
	const workers = 32
	ids := make(chan uint32, workers)
	var wg sync.WaitGroup
	wg.Add(workers)
	for i := 0; i < workers; i++ {
		go func() {
			defer wg.Done()
			ids <- NewJob("concurrent", true, nil).ID()
		}()
	}
	wg.Wait()
	close(ids)

	seen := make(map[uint32]bool, workers)
	for id := range ids {
		if id == 0 {
			t.Errorf("got zero job ID")
		}
		if seen[id] {
			t.Errorf("duplicate job ID generated: %d", id)
		}
		seen[id] = true
	}
	if len(seen) != workers {
		t.Errorf("unique ID count = %d, want %d", len(seen), workers)
	}
}
