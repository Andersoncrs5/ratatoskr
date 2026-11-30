package clock_test

import (
	"context"
	"testing"
	"time"

	"go.uber.org/goleak"

	"github.com/Andersoncrs5/ratatoskr/internal/clock"
)

func TestMain(m *testing.M) {
	goleak.VerifyTestMain(m)
}

var epoch = time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)

func received(ch <-chan time.Time) (time.Time, bool) {
	select {
	case v := <-ch:
		return v, true
	default:
		return time.Time{}, false
	}
}

func TestFake_NowAndAdvance(t *testing.T) {
	fc := clock.NewFake(epoch)

	if got := fc.Now(); !got.Equal(epoch) {
		t.Fatalf("Now() = %v, want %v", got, epoch)
	}
	fc.Advance(90 * time.Second)
	if got := fc.Since(epoch); got != 90*time.Second {
		t.Fatalf("Since() = %v, want 90s", got)
	}
}

func TestFake_TimerFiresOnlyWhenDue(t *testing.T) {
	fc := clock.NewFake(epoch)
	tm := fc.NewTimer(10 * time.Second)

	fc.Advance(9 * time.Second)
	if _, ok := received(tm.C()); ok {
		t.Fatal("timer fired before its deadline")
	}

	fc.Advance(1 * time.Second)
	v, ok := received(tm.C())
	if !ok {
		t.Fatal("timer did not fire at its deadline")
	}
	if want := epoch.Add(10 * time.Second); !v.Equal(want) {
		t.Fatalf("fired with %v, want %v", v, want)
	}
	if n := fc.Waiters(); n != 0 {
		t.Fatalf("Waiters() = %d after firing, want 0", n)
	}
}

func TestFake_TimerFiresAtExactInstantDuringLongAdvance(t *testing.T) {
	fc := clock.NewFake(epoch)
	tm := fc.NewTimer(3 * time.Second)

	fc.Advance(1 * time.Hour)

	v, ok := received(tm.C())
	if !ok {
		t.Fatal("timer did not fire")
	}
	if want := epoch.Add(3 * time.Second); !v.Equal(want) {
		t.Fatalf("fired with %v, want the due instant %v", v, want)
	}
}

func TestFake_TimerStop(t *testing.T) {
	fc := clock.NewFake(epoch)
	tm := fc.NewTimer(5 * time.Second)

	if !tm.Stop() {
		t.Fatal("Stop() on active timer = false, want true")
	}
	if tm.Stop() {
		t.Fatal("second Stop() = true, want false")
	}
	fc.Advance(time.Minute)
	if _, ok := received(tm.C()); ok {
		t.Fatal("stopped timer fired")
	}
}

func TestFake_TimerResetDiscardsStaleValue(t *testing.T) {
	fc := clock.NewFake(epoch)
	tm := fc.NewTimer(1 * time.Second)
	fc.Advance(1 * time.Second) // dispara; valor fica no buffer sem ser lido

	if tm.Reset(5 * time.Second) {
		t.Fatal("Reset() on fired timer = true, want false")
	}
	if _, ok := received(tm.C()); ok {
		t.Fatal("stale value received after Reset (Go 1.23 semantics violated)")
	}

	fc.Advance(4 * time.Second)
	if _, ok := received(tm.C()); ok {
		t.Fatal("reset timer fired too early")
	}
	fc.Advance(1 * time.Second)
	if _, ok := received(tm.C()); !ok {
		t.Fatal("reset timer did not fire")
	}
}

func TestFake_ZeroDurationTimerFiresImmediately(t *testing.T) {
	fc := clock.NewFake(epoch)
	if _, ok := received(fc.After(0)); !ok {
		t.Fatal("After(0) did not fire immediately")
	}
}

func TestFake_FiringOrder(t *testing.T) {
	fc := clock.NewFake(epoch)
	late := fc.NewTimer(20 * time.Second)
	early := fc.NewTimer(10 * time.Second)

	fc.Advance(30 * time.Second)

	e, _ := received(early.C())
	l, _ := received(late.C())
	if !e.Before(l) {
		t.Fatalf("early fired at %v, late at %v: wrong order", e, l)
	}
}

func TestFake_Ticker(t *testing.T) {
	fc := clock.NewFake(epoch)
	tk := fc.NewTicker(time.Second)
	defer tk.Stop()

	for i := 1; i <= 3; i++ {
		fc.Advance(time.Second)
		v, ok := received(tk.C())
		if !ok {
			t.Fatalf("tick %d not received", i)
		}
		if want := epoch.Add(time.Duration(i) * time.Second); !v.Equal(want) {
			t.Fatalf("tick %d = %v, want %v", i, v, want)
		}
	}
}

func TestFake_TickerDropsTicksForSlowConsumer(t *testing.T) {
	fc := clock.NewFake(epoch)
	tk := fc.NewTicker(time.Second)
	defer tk.Stop()

	fc.Advance(5 * time.Second) // 5 ticks, ninguém lendo

	v, ok := received(tk.C())
	if !ok {
		t.Fatal("no tick buffered")
	}
	if want := epoch.Add(time.Second); !v.Equal(want) {
		t.Fatalf("buffered tick = %v, want first tick %v", v, want)
	}
	if _, ok := received(tk.C()); ok {
		t.Fatal("more than one tick buffered; channel must have capacity 1")
	}
}

func TestFake_TickerStopAndReset(t *testing.T) {
	fc := clock.NewFake(epoch)
	tk := fc.NewTicker(time.Second)

	tk.Stop()
	fc.Advance(10 * time.Second)
	if _, ok := received(tk.C()); ok {
		t.Fatal("stopped ticker ticked")
	}

	tk.Reset(3 * time.Second)
	fc.Advance(2 * time.Second)
	if _, ok := received(tk.C()); ok {
		t.Fatal("reset ticker ticked too early")
	}
	fc.Advance(1 * time.Second)
	if _, ok := received(tk.C()); !ok {
		t.Fatal("reset ticker did not tick")
	}
	tk.Stop()
}

// Simula o uso real: uma goroutine espera um timeout (como o maxWait do fetch)
// e o teste avança o relógio sem nenhum time.Sleep.
func TestFake_BlockUntilWithGoroutine(t *testing.T) {
	fc := clock.NewFake(epoch)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second) // guarda contra travar o teste
	defer cancel()

	done := make(chan time.Time)
	go func() {
		done <- <-fc.After(30 * time.Second)
	}()

	if err := fc.BlockUntil(ctx, 1); err != nil {
		t.Fatalf("BlockUntil: %v", err)
	}
	fc.Advance(30 * time.Second)

	select {
	case v := <-done:
		if want := epoch.Add(30 * time.Second); !v.Equal(want) {
			t.Fatalf("got %v, want %v", v, want)
		}
	case <-ctx.Done():
		t.Fatal("goroutine never observed the timer")
	}
}

func TestFake_BlockUntilRespectsContext(t *testing.T) {
	fc := clock.NewFake(epoch)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	if err := fc.BlockUntil(ctx, 1); err == nil {
		t.Fatal("BlockUntil with canceled ctx returned nil")
	}
}

func TestFake_NewTickerPanicsOnNonPositive(t *testing.T) {
	defer func() {
		if recover() == nil {
			t.Fatal("NewTicker(0) did not panic")
		}
	}()
	clock.NewFake(epoch).NewTicker(0)
}

func TestReal_TimerAndTicker(t *testing.T) {
	c := clock.New()

	start := c.Now()
	<-c.NewTimer(time.Millisecond).C()
	if c.Since(start) <= 0 {
		t.Fatal("real clock did not advance")
	}

	tk := c.NewTicker(time.Millisecond)
	<-tk.C()
	tk.Stop()
}