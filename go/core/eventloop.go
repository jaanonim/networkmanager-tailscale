// SPDX-License-Identifier: GPL-2.0-or-later
package core

import (
	"context"
	"errors"
	"time"
)

var ErrEventStreamClosed = errors.New("state event stream closed")

// ReconcileOnChanges runs once at startup and then only on notifications.
// A short coalescing window combines related notifications; bounded backoff
// retries actual errors. A successful idle loop has no running timer.
func ReconcileOnChanges(ctx context.Context, changes <-chan struct{}, debounce, retry time.Duration, maxRetries int, reconcile func(context.Context) error) error {
	failures := 0
	for {
		if err := ctx.Err(); err != nil {
			return err
		}
		err := reconcile(ctx)
		var timer *time.Timer
		var wake <-chan time.Time
		if err == nil {
			failures = 0
		} else if failures < maxRetries {
			timer = time.NewTimer(retry * time.Duration(1<<min(failures, 10)))
			wake = timer.C
			failures++
		}
		select {
		case <-ctx.Done():
			if timer != nil {
				timer.Stop()
			}
			return ctx.Err()
		case <-wake:
			continue
		case _, ok := <-changes:
			if timer != nil {
				timer.Stop()
			}
			if !ok {
				return ErrEventStreamClosed
			}
			failures = 0
		}
		if err := coalesce(ctx, changes, debounce); err != nil {
			return err
		}
	}
}

func coalesce(ctx context.Context, changes <-chan struct{}, delay time.Duration) error {
	if delay <= 0 {
		return nil
	}
	timer := time.NewTimer(delay)
	defer timer.Stop()
	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-timer.C:
			return nil
		case _, ok := <-changes:
			if !ok {
				return ErrEventStreamClosed
			}
		}
	}
}
