package host

import (
	"context"
	"errors"
	"testing"
	"time"
)

func TestWithTimeoutPausesAndResumes(t *testing.T) {
	op, cancel := WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()

	wait, endWait := BeginUserWait(op, time.Second)
	time.Sleep(90 * time.Millisecond)
	select {
	case <-op.Done():
		t.Fatalf("operation timeout fired while the user was being asked: %v", op.Err())
	default:
	}
	if wait.Err() != nil {
		t.Fatalf("user wait ended early: %v", wait.Err())
	}
	endWait()

	select {
	case <-op.Done():
		if !errors.Is(op.Err(), context.DeadlineExceeded) {
			t.Fatalf("resumed timeout error = %v", op.Err())
		}
	case <-time.After(200 * time.Millisecond):
		t.Fatal("resumed operation timeout did not fire")
	}
}

func TestUserWaitHasItsOwnLimit(t *testing.T) {
	op, cancel := WithTimeout(context.Background(), time.Second)
	defer cancel()
	wait, endWait := BeginUserWait(op, 30*time.Millisecond)
	defer endWait()

	select {
	case <-wait.Done():
		if !errors.Is(wait.Err(), context.DeadlineExceeded) {
			t.Fatalf("user wait error = %v", wait.Err())
		}
	case <-time.After(200 * time.Millisecond):
		t.Fatal("user wait limit did not fire")
	}
	if op.Err() != nil {
		t.Fatalf("user wait limit also canceled the operation: %v", op.Err())
	}
}

func TestCancelDuringUserWait(t *testing.T) {
	op, cancel := WithTimeout(context.Background(), time.Second)
	wait, endWait := BeginUserWait(op, time.Second)
	defer endWait()
	cancel()

	select {
	case <-wait.Done():
		if !errors.Is(wait.Err(), context.Canceled) || !errors.Is(op.Err(), context.Canceled) {
			t.Fatalf("canceled: wait=%v op=%v", wait.Err(), op.Err())
		}
	case <-time.After(200 * time.Millisecond):
		t.Fatal("parent cancellation did not reach a paused wait")
	}
}

func TestSilentAndPromptScopeSurviveTimeout(t *testing.T) {
	ctx := WithPromptScope(WithSilent(context.Background()), NewPromptScope())
	timed, cancel := WithTimeout(ctx, time.Second)
	defer cancel()
	if !IsSilent(timed) {
		t.Fatal("silent marker was lost")
	}
	SuppressPrompts(timed, "https://a.test")
	if !PromptsSuppressed(timed, "https://a.test") {
		t.Fatal("prompt suppression was lost")
	}
	if PromptsSuppressed(timed, "https://b.test") {
		t.Fatal("another source was suppressed")
	}
}

func TestPauseTimeoutClock(t *testing.T) {
	plainResume := PauseTimeout(context.Background())
	plainResume()

	op, cancel := WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()
	resume := PauseTimeout(op)
	time.Sleep(90 * time.Millisecond)
	if op.Err() != nil {
		t.Fatalf("timeout fired while paused by PauseTimeout: %v", op.Err())
	}
	resume()
	resume() // resume must be idempotent

	select {
	case <-op.Done():
		if !errors.Is(op.Err(), context.DeadlineExceeded) {
			t.Fatalf("resumed timeout error = %v", op.Err())
		}
	case <-time.After(300 * time.Millisecond):
		t.Fatal("timeout did not fire after PauseTimeout resume")
	}

	op2, cancel2 := WithTimeout(context.Background(), time.Second)
	resume2 := PauseTimeout(op2)
	cancel2()
	select {
	case <-op2.Done():
		if !errors.Is(op2.Err(), context.Canceled) {
			t.Fatalf("canceled while paused err = %v", op2.Err())
		}
	case <-time.After(200 * time.Millisecond):
		t.Fatal("cancel did not close paused context")
	}
	resume2()
	if !errors.Is(op2.Err(), context.Canceled) {
		t.Fatalf("resume overwrote cancellation: %v", op2.Err())
	}
}

func TestTimeoutStaysPausedUntilTheLastWaitEnds(t *testing.T) {
	op, cancel := WithTimeout(context.Background(), 40*time.Millisecond)
	defer cancel()
	_, endFirst := BeginUserWait(op, time.Second)
	_, endSecond := BeginUserWait(op, time.Second)
	endFirst()
	time.Sleep(80 * time.Millisecond)
	if op.Err() != nil {
		t.Fatalf("the clock ran while a second prompt was open: %v", op.Err())
	}
	endSecond()
	select {
	case <-op.Done():
	case <-time.After(time.Second):
		t.Fatal("the clock did not go on after the last prompt")
	}
}
