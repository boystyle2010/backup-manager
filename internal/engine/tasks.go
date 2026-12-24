package engine

import (
	"context"
	"sync"
	"time"
)

// TaskState is GET /api/task-status.
type TaskState struct {
	Active    bool    `json:"active"`
	TaskType  string  `json:"task_type"`
	Title     string  `json:"title"`
	Detail    string  `json:"detail"`
	Progress  int     `json:"progress"`
	Status    string  `json:"status"`
	UpdatedAt float64 `json:"updated_at"`
}

// Tasks allows one task at a time. Each claimed task gets a Run with its own context; Cancel
// cancels it (killing rclone / zstd / docker exec). Updates from an older Run are ignored, so a
// cancelled task that is still cleaning up can never overwrite the state of the next one.
type Tasks struct {
	mu     sync.Mutex
	st     TaskState
	gen    int
	cancel context.CancelFunc
	done   chan struct{}
	closed bool // shutting down: no new tasks
}

func NewTasks() *Tasks {
	return &Tasks{st: TaskState{Status: "idle"}}
}

type Run struct {
	t     *Tasks
	gen   int
	done  chan struct{}
	once  sync.Once
	final *TaskState // last finished state (active=false), shown once the job's goroutine ends
	Ctx   context.Context
}

func now() float64 { return float64(time.Now().UnixNano()) / 1e9 }

// Claim marks a new task as running unless one is active. A cancelled task gets a few seconds to
// finish its cleanup first. Returns nil when busy. Call Finish when the task's goroutine ends.
func (t *Tasks) Claim(typ, title, detail string, progress int) *Run {
	t.mu.Lock()
	if t.st.Active || t.closed {
		t.mu.Unlock()
		return nil
	}
	done := t.done
	t.mu.Unlock()
	if done != nil {
		select {
		case <-done:
		case <-time.After(5 * time.Second):
			return nil
		}
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.st.Active || t.done != nil || t.closed {
		return nil // someone else claimed meanwhile, or shutting down
	}
	ctx, cancel := context.WithCancel(context.Background())
	t.gen++
	r := &Run{t: t, gen: t.gen, done: make(chan struct{}), Ctx: ctx}
	t.cancel, t.done = cancel, r.done
	t.st = TaskState{true, typ, title, detail, progress, "running", now()}
	return r
}

// Update sets the task state. A finished state (active=false: completed / error / cancelled ...) is
// published when the job ends (Finish), so history and report are written before the UI sees it.
func (r *Run) Update(active bool, typ, title, detail string, progress int, status string) {
	r.t.mu.Lock()
	defer r.t.mu.Unlock()
	if r.gen != r.t.gen || !r.t.st.Active {
		return // a newer task, or cancelled by the user
	}
	st := TaskState{active, typ, title, detail, progress, status, now()}
	if !active {
		r.final = &st
		return
	}
	r.final = nil
	r.t.st = st
}

// State is the state as this job set it last (including a finished state not published yet).
func (r *Run) State() TaskState {
	r.t.mu.Lock()
	defer r.t.mu.Unlock()
	if r.final != nil && r.gen == r.t.gen && r.t.st.Active {
		return *r.final
	}
	return r.t.st
}

// Cancelled reports whether the user cancelled this task.
func (r *Run) Cancelled() bool { return r.Ctx.Err() != nil }

// check returns a CancelError with msg when the task was cancelled.
func (r *Run) check(msg string) error {
	if r.Ctx.Err() != nil {
		return &CancelError{msg}
	}
	return nil
}

// Finish marks the task's goroutine as ended.
func (r *Run) Finish() {
	r.once.Do(func() {
		r.t.mu.Lock()
		defer r.t.mu.Unlock()
		if r.gen == r.t.gen {
			if r.t.st.Active {
				if r.final != nil {
					r.final.UpdatedAt = now()
					r.t.st = *r.final
				} else { // ended without a final state: never leave the UI spinning
					r.t.st.Active = false
					r.t.st.Status = "error"
				}
			}
			r.t.cancel()
			r.t.done = nil
		}
		close(r.done)
	})
}

// WaitIdle blocks until no task is running and the previous task has finished cleanup.
// False once Shutdown has refused new work, so a waiter does not spin until process death.
func (t *Tasks) WaitIdle() bool {
	for {
		t.mu.Lock()
		if t.closed {
			t.mu.Unlock()
			return false
		}
		done := t.done
		active := t.st.Active
		t.mu.Unlock()
		if !active && done == nil {
			return true
		}
		if done == nil {
			time.Sleep(20 * time.Millisecond)
			continue
		}
		select {
		case <-done:
		case <-time.After(250 * time.Millisecond):
		}
	}
}

func (t *Tasks) State() TaskState {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.st
}

// Cancel stops the running task.
func (t *Tasks) Cancel() {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.cancel != nil {
		t.cancel()
	}
	t.st = TaskState{false, t.st.TaskType, "Đã hủy tiến trình!", "Người dùng đã dừng tác vụ", 100, "cancelled", now()}
}

// Shutdown refuses new tasks, cancels the running one and waits up to timeout for its cleanup
// (restart the app it stopped, remove temp files, write history). False if it did not finish in time.
func (t *Tasks) Shutdown(timeout time.Duration) bool {
	t.mu.Lock()
	t.closed = true
	done := t.done
	if t.cancel != nil && done != nil {
		t.cancel()
	}
	t.mu.Unlock()
	if done == nil {
		return true
	}
	select {
	case <-done:
		return true
	case <-time.After(timeout):
		return false
	}
}
