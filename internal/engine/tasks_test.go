package engine

import (
	"testing"
	"time"
)

func TestTasks(t *testing.T) {
	ts := NewTasks()
	r := ts.Claim("backup", "a", "", 5)
	if r == nil || ts.Claim("verify", "b", "", 1) != nil {
		t.Fatal("second task claimed")
	}
	r.Update(false, "backup", "done", "", 100, "completed")
	if ts.State().Active != true || r.State().Status != "completed" {
		t.Fatal("finished state must wait for Finish")
	}
	r.Finish()
	if st := ts.State(); st.Active || st.Status != "completed" {
		t.Fatalf("%+v", st)
	}
	// cancel: the old run cannot overwrite the next task
	r1 := ts.Claim("backup", "x", "", 5)
	ts.Cancel()
	if !r1.Cancelled() || ts.State().Status != "cancelled" {
		t.Fatal("cancel")
	}
	go func() { time.Sleep(50 * time.Millisecond); r1.Finish() }()
	r2 := ts.Claim("verify", "y", "", 1) // waits for r1 to finish
	if r2 == nil {
		t.Fatal("claim after cancel")
	}
	r1.Update(true, "backup", "stale", "", 50, "running")
	if ts.State().Title != "y" {
		t.Fatal("stale update applied")
	}
	r2.Finish()
	if st := ts.State(); st.Active || st.Status != "error" {
		t.Fatalf("finish without final state: %+v", st)
	}
}

func TestShutdownCancelsAndWaits(t *testing.T) {
	ts := NewTasks()
	r := ts.Claim("backup", "x", "", 0)
	cleaned := make(chan struct{})
	go func() {
		<-r.Ctx.Done()
		time.Sleep(100 * time.Millisecond) // cleanup
		close(cleaned)
		r.Finish()
	}()
	if !ts.Shutdown(2 * time.Second) {
		t.Fatal("shutdown did not wait for the task")
	}
	select {
	case <-cleaned:
	default:
		t.Fatal("returned before the cleanup")
	}
	if ts.Claim("backup", "y", "", 0) != nil {
		t.Fatal("a new task started during shutdown")
	}
	if !NewTasks().Shutdown(time.Millisecond) {
		t.Fatal("idle shutdown")
	}
}
