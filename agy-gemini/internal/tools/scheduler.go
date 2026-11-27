package tools

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

// ScheduledJob represents a one-shot timer or recurring 5-field cron task.
type ScheduledJob struct {
	ID              string `json:"id"`
	Prompt          string `json:"prompt"`
	DurationSeconds int    `json:"duration_seconds,omitempty"`
	CronExpression  string `json:"cron_expression,omitempty"`
	MaxIterations   int    `json:"max_iterations,omitempty"`
	Iterations      int    `json:"iterations"`
	CreatedAt       int64  `json:"created_at"`
	Active          bool   `json:"active"`
}

type activeJob struct {
	job    ScheduledJob
	cancel context.CancelFunc
}

// Scheduler executes local one-shot timers and 5-field cron jobs.
type Scheduler struct {
	onTrigger func(ScheduledJob)
	seq       atomic.Uint64

	mu     sync.Mutex
	jobs   map[string]*activeJob
	closed bool
}

// NewScheduler constructs a Scheduler that calls onTrigger whenever a job fires.
func NewScheduler(onTrigger func(ScheduledJob)) *Scheduler {
	return &Scheduler{
		onTrigger: onTrigger,
		jobs:      make(map[string]*activeJob),
	}
}

// Close cancels all active scheduled jobs.
func (s *Scheduler) Close() {
	if s == nil {
		return
	}
	s.mu.Lock()
	s.closed = true
	cancels := make([]context.CancelFunc, 0, len(s.jobs))
	for _, aj := range s.jobs {
		aj.job.Active = false
		cancels = append(cancels, aj.cancel)
	}
	s.mu.Unlock()
	for _, c := range cancels {
		c()
	}
}

// Cancel stops a scheduled job by ID.
func (s *Scheduler) Cancel(id string) bool {
	s.mu.Lock()
	aj, ok := s.jobs[id]
	if ok {
		aj.job.Active = false
		cancel := aj.cancel
		s.mu.Unlock()
		cancel()
		return true
	}
	s.mu.Unlock()
	return false
}

// List returns snapshots of all scheduled jobs.
func (s *Scheduler) List() []ScheduledJob {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]ScheduledJob, 0, len(s.jobs))
	for _, aj := range s.jobs {
		out = append(out, aj.job)
	}
	return out
}

// ScheduleTimer creates a one-shot timer that fires after d.
func (s *Scheduler) ScheduleTimer(prompt string, d time.Duration) (ScheduledJob, error) {
	if prompt == "" {
		return ScheduledJob{}, errors.New("Prompt is required")
	}
	if d <= 0 {
		return ScheduledJob{}, errors.New("duration must be positive")
	}

	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return ScheduledJob{}, errors.New("scheduler is closed")
	}
	id := fmt.Sprintf("sched-%d", s.seq.Add(1))
	jobCtx, cancel := context.WithCancel(context.Background())
	aj := &activeJob{
		job: ScheduledJob{
			ID:              id,
			Prompt:          prompt,
			DurationSeconds: int(d.Seconds()),
			MaxIterations:   1,
			CreatedAt:       time.Now().Unix(),
			Active:          true,
		},
		cancel: cancel,
	}
	s.jobs[id] = aj
	snap := aj.job
	s.mu.Unlock()

	go func() {
		timer := time.NewTimer(d)
		defer timer.Stop()
		select {
		case <-jobCtx.Done():
			return
		case <-timer.C:
			s.mu.Lock()
			aj.job.Iterations++
			aj.job.Active = false
			fired := aj.job
			cb := s.onTrigger
			s.mu.Unlock()
			if cb != nil {
				cb(fired)
			}
		}
	}()

	return snap, nil
}

// ScheduleCron creates a recurring 5-field cron job.
func (s *Scheduler) ScheduleCron(prompt, expr string, maxIterations int) (ScheduledJob, error) {
	if prompt == "" {
		return ScheduledJob{}, errors.New("Prompt is required")
	}
	spec, err := ParseCron(expr)
	if err != nil {
		return ScheduledJob{}, err
	}
	if maxIterations < 0 {
		maxIterations = 0
	}

	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return ScheduledJob{}, errors.New("scheduler is closed")
	}
	id := fmt.Sprintf("sched-%d", s.seq.Add(1))
	jobCtx, cancel := context.WithCancel(context.Background())
	aj := &activeJob{
		job: ScheduledJob{
			ID:             id,
			Prompt:         prompt,
			CronExpression: expr,
			MaxIterations:  maxIterations,
			CreatedAt:      time.Now().Unix(),
			Active:         true,
		},
		cancel: cancel,
	}
	s.jobs[id] = aj
	snap := aj.job
	s.mu.Unlock()

	go func() {
		for {
			next, err := spec.Next(time.Now())
			if err != nil {
				s.mu.Lock()
				aj.job.Active = false
				s.mu.Unlock()
				return
			}
			wait := time.Until(next)
			if wait < 0 {
				wait = 0
			}
			timer := time.NewTimer(wait)
			select {
			case <-jobCtx.Done():
				timer.Stop()
				return
			case <-timer.C:
			}

			s.mu.Lock()
			if !aj.job.Active {
				s.mu.Unlock()
				return
			}
			aj.job.Iterations++
			done := aj.job.MaxIterations > 0 && aj.job.Iterations >= aj.job.MaxIterations
			if done {
				aj.job.Active = false
			}
			fired := aj.job
			cb := s.onTrigger
			s.mu.Unlock()

			if cb != nil {
				cb(fired)
			}
			if done {
				return
			}
		}
	}()

	return snap, nil
}

// HandleSchedule implements the schedule client tool.
func (s *Scheduler) HandleSchedule(_ context.Context, _ *ExecContext, args map[string]any) ToolResult {
	prompt := strings.TrimSpace(ArgString(args, "Prompt", ""))
	if prompt == "" {
		return ErrorResult("Prompt is required")
	}
	_, hasDur := args["DurationSeconds"]
	_, hasCron := args["CronExpression"]
	durSec := ArgInt(args, "DurationSeconds", 0)
	cronExpr := strings.TrimSpace(ArgString(args, "CronExpression", ""))

	useDur := hasDur && durSec > 0
	useCron := hasCron && cronExpr != ""
	if useDur == useCron {
		return ErrorResult("exactly one of DurationSeconds or CronExpression must be specified")
	}

	if useDur {
		job, err := s.ScheduleTimer(prompt, time.Duration(durSec)*time.Second)
		if err != nil {
			return ErrorResult(err.Error())
		}
		return OKResult(map[string]any{
			"job_id":           job.ID,
			"kind":             "timer",
			"duration_seconds": durSec,
			"active":           job.Active,
		})
	}

	maxIter := ArgInt(args, "MaxIterations", 0)
	job, err := s.ScheduleCron(prompt, cronExpr, maxIter)
	if err != nil {
		return ErrorResult(err.Error())
	}
	spec, _ := ParseCron(cronExpr)
	nextTime, _ := spec.Next(time.Now())
	return OKResult(map[string]any{
		"job_id":          job.ID,
		"kind":            "cron",
		"cron_expression": cronExpr,
		"max_iterations":  maxIter,
		"next_fire":       nextTime.UTC().Format(time.RFC3339),
		"active":          job.Active,
	})
}

// CronSpec is a parsed standard 5-field cron schedule (minute, hour, day-of-month, month, day-of-week).
type CronSpec struct {
	Minutes [60]bool
	Hours   [24]bool
	DOM     [32]bool // 1..31
	Months  [13]bool // 1..12
	DOW     [7]bool  // 0=Sunday..6=Saturday
}

// ParseCron parses a standard 5-field cron expression.
func ParseCron(expr string) (*CronSpec, error) {
	fields := strings.Fields(expr)
	if len(fields) != 5 {
		return nil, fmt.Errorf("cron expression must have 5 fields, got %d", len(fields))
	}
	spec := &CronSpec{}

	mins, err := parseCronField(fields[0], 0, 59, false)
	if err != nil {
		return nil, fmt.Errorf("cron minute: %w", err)
	}
	for _, v := range mins {
		spec.Minutes[v] = true
	}

	hours, err := parseCronField(fields[1], 0, 23, false)
	if err != nil {
		return nil, fmt.Errorf("cron hour: %w", err)
	}
	for _, v := range hours {
		spec.Hours[v] = true
	}

	doms, err := parseCronField(fields[2], 1, 31, false)
	if err != nil {
		return nil, fmt.Errorf("cron day-of-month: %w", err)
	}
	for _, v := range doms {
		spec.DOM[v] = true
	}

	months, err := parseCronField(fields[3], 1, 12, false)
	if err != nil {
		return nil, fmt.Errorf("cron month: %w", err)
	}
	for _, v := range months {
		spec.Months[v] = true
	}

	dows, err := parseCronField(fields[4], 0, 7, true)
	if err != nil {
		return nil, fmt.Errorf("cron day-of-week: %w", err)
	}
	for _, v := range dows {
		spec.DOW[v%7] = true
	}

	return spec, nil
}

func parseCronField(field string, minVal, maxVal int, wrapSeven bool) ([]int, error) {
	var vals []int
	for _, part := range strings.Split(field, ",") {
		part = strings.TrimSpace(part)
		if part == "" {
			return nil, errors.New("empty cron element")
		}
		step := 1
		rangePart := part
		if strings.Contains(part, "/") {
			pieces := strings.Split(part, "/")
			if len(pieces) != 2 {
				return nil, fmt.Errorf("invalid step syntax %q", part)
			}
			rangePart = pieces[0]
			var err error
			step, err = strconv.Atoi(pieces[1])
			if err != nil || step <= 0 {
				return nil, fmt.Errorf("invalid step value %q", pieces[1])
			}
		}

		var start, end int
		if rangePart == "*" {
			start = minVal
			end = maxVal
			if wrapSeven && end == 7 {
				end = 6
			}
		} else if strings.Contains(rangePart, "-") {
			bounds := strings.Split(rangePart, "-")
			if len(bounds) != 2 {
				return nil, fmt.Errorf("invalid range %q", rangePart)
			}
			var err error
			start, err = strconv.Atoi(bounds[0])
			if err != nil {
				return nil, fmt.Errorf("invalid range start %q", bounds[0])
			}
			end, err = strconv.Atoi(bounds[1])
			if err != nil {
				return nil, fmt.Errorf("invalid range end %q", bounds[1])
			}
		} else {
			v, err := strconv.Atoi(rangePart)
			if err != nil {
				return nil, fmt.Errorf("invalid value %q", rangePart)
			}
			start = v
			if strings.Contains(part, "/") {
				end = maxVal
			} else {
				end = v
			}
		}

		if start < minVal || end > maxVal || start > end {
			return nil, fmt.Errorf("value out of bounds [%d..%d]: %q", minVal, maxVal, part)
		}
		for v := start; v <= end; v += step {
			vals = append(vals, v)
		}
	}
	if len(vals) == 0 {
		return nil, errors.New("no values matched")
	}
	return vals, nil
}

// Next returns the next matching time strictly after after (truncated to minute granularity).
func (c *CronSpec) Next(after time.Time) (time.Time, error) {
	t := after.Truncate(time.Minute).Add(time.Minute)
	limit := t.Add(4 * 366 * 24 * time.Hour)
	for !t.After(limit) {
		if !c.Months[int(t.Month())] {
			t = time.Date(t.Year(), t.Month()+1, 1, 0, 0, 0, 0, t.Location())
			continue
		}
		if !c.DOM[t.Day()] || !c.DOW[int(t.Weekday())] {
			t = time.Date(t.Year(), t.Month(), t.Day()+1, 0, 0, 0, 0, t.Location())
			continue
		}
		if !c.Hours[t.Hour()] {
			t = time.Date(t.Year(), t.Month(), t.Day(), t.Hour()+1, 0, 0, 0, t.Location())
			continue
		}
		if !c.Minutes[t.Minute()] {
			t = t.Add(time.Minute)
			continue
		}
		return t, nil
	}
	return time.Time{}, errors.New("no matching cron fire time within 4 years")
}
