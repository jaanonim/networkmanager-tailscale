package core

import (
	"context"
	"errors"
	"net/netip"
	"testing"
	"time"
)

func receiveCall(t *testing.T, calls <-chan struct{}) {
	t.Helper()
	select {
	case <-calls:
	case <-time.After(time.Second):
		t.Fatal("expected reconciliation")
	}
}

func expectIdle(t *testing.T, calls <-chan struct{}) {
	t.Helper()
	select {
	case <-calls:
		t.Fatal("unexpected reconciliation without event or outstanding retry")
	case <-time.After(100 * time.Millisecond):
	}
}

func TestReconcileIdleAndBurst(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	changes := make(chan struct{}, 20)
	calls := make(chan struct{}, 20)
	done := make(chan error, 1)
	go func() {
		done <- ReconcileOnChanges(ctx, changes, 10*time.Millisecond, time.Millisecond, 3, func(context.Context) error {
			calls <- struct{}{}
			return nil
		})
	}()
	receiveCall(t, calls)
	expectIdle(t, calls)
	for i := 0; i < 10; i++ {
		changes <- struct{}{}
	}
	receiveCall(t, calls)
	expectIdle(t, calls)
	cancel()
	if err := <-done; !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
}

func TestReconcileRetriesOnlyErrors(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	changes := make(chan struct{}, 1)
	calls := make(chan struct{}, 20)
	done := make(chan error, 1)
	go func() {
		n := 0
		done <- ReconcileOnChanges(ctx, changes, 0, time.Millisecond, 2, func(context.Context) error {
			n++
			calls <- struct{}{}
			if n <= 3 {
				return errors.New("temporarily unavailable")
			}
			return nil
		})
	}()
	for i := 0; i < 3; i++ {
		receiveCall(t, calls)
	}
	expectIdle(t, calls)
	changes <- struct{}{}
	receiveCall(t, calls)
	expectIdle(t, calls)
	cancel()
	if err := <-done; !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
}

func TestReconcileStreamClosed(t *testing.T) {
	changes := make(chan struct{})
	close(changes)
	if err := ReconcileOnChanges(context.Background(), changes, 0, time.Millisecond, 2, func(context.Context) error { return nil }); !errors.Is(err, ErrEventStreamClosed) {
		t.Fatal(err)
	}
}

// The active VPN monitor must also stay idle while the backend is healthy.
func TestActiveMonitorDoesNotPoll(t *testing.T) {
	f := newFake()
	f.s = Snapshot{"target", "Running", true}
	b := &countingBackend{fake: f, reads: make(chan struct{}, 20)}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	ready := make(chan struct{})
	done := make(chan error, 1)
	go func() {
		done <- Run(ctx, b, "target", opts(), func(_ netip.Addr) error {
			close(ready)
			return nil
		})
	}()
	select {
	case <-ready:
	case <-time.After(time.Second):
		t.Fatal("activation did not complete")
	}
	for len(b.reads) > 0 {
		<-b.reads
	}
	expectIdle(t, b.reads)
	f.external(Snapshot{"target", "Stopped", false})
	select {
	case err := <-done:
		if !errors.Is(err, ErrExternal) {
			t.Fatal(err)
		}
	case <-time.After(time.Second):
		t.Fatal("external down was not observed")
	}
}

type countingBackend struct {
	*fake
	reads chan struct{}
}

func (b *countingBackend) Snapshot(ctx context.Context) (Snapshot, error) {
	b.reads <- struct{}{}
	return b.fake.Snapshot(ctx)
}
