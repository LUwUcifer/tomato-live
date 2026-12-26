// Package jobs moves outbox events onto an Asynq queue and runs the
// dispatch worker and periodic sweep.
package jobs

import (
	"context"
	"errors"
	"log"
	"time"

	"github.com/hibiken/asynq"

	"tomatolive/internal/dispatch"
	"tomatolive/internal/model"
)

const (
	taskDispatch = "dispatch:order" // payload: order ID
	relayEvery   = 200 * time.Millisecond
	sweepEvery   = 5 * time.Second
	batch        = 100
)

type Outbox interface {
	Relay(ctx context.Context, limit int, publish func(model.Event) error) (int, error)
	// Notify tells tracking clients that an order changed.
	Notify(ctx context.Context, orderID string) error
}

// Start runs the worker, relay and sweep until stop is called.
func Start(redisAddr string, outbox Outbox, engine dispatch.Engine) (stop func(), err error) {
	opt := asynq.RedisClientOpt{Addr: redisAddr}
	client := asynq.NewClient(opt)
	server := asynq.NewServer(opt, asynq.Config{
		Concurrency:              10,
		DelayedTaskCheckInterval: time.Second,
		LogLevel:                 asynq.WarnLevel,
	})
	mux := asynq.NewServeMux()
	mux.HandleFunc(taskDispatch, func(ctx context.Context, t *asynq.Task) error {
		// Failures are logged, not retried: the sweep queues the order again.
		if err := engine.Dispatch(ctx, string(t.Payload()), time.Now()); err != nil {
			log.Printf("dispatch: order %s: %v", t.Payload(), err)
		}
		return nil
	})
	if err := server.Start(mux); err != nil {
		_ = client.Close()
		return nil, err
	}

	enqueue := func(orderID string, opts ...asynq.Option) error {
		opts = append(opts, asynq.MaxRetry(0))
		_, err := client.Enqueue(asynq.NewTask(taskDispatch, []byte(orderID)), opts...)
		if errors.Is(err, asynq.ErrTaskIDConflict) {
			return nil // already queued
		}
		return err
	}
	ctx, cancel := context.WithCancel(context.Background())
	publish := func(e model.Event) error {
		// Offers are private to the rider; every other event may change
		// what the customer sees.
		if e.Kind != "offer.created" {
			if err := outbox.Notify(ctx, e.OrderID); err != nil {
				return err
			}
		}
		switch e.Kind {
		case "order.READY", "rider.offline":
			return enqueue(e.OrderID)
		case "offer.created":
			// The queue keeps whole seconds, so allow one extra.
			return enqueue(e.OrderID, asynq.ProcessAt(e.ExpiresAt.Add(time.Second)))
		}
		return nil // no job for this event yet
	}

	done := make(chan struct{}, 2)
	every := func(d time.Duration, fn func()) {
		t := time.NewTicker(d)
		defer t.Stop()
		for {
			select {
			case <-ctx.Done():
				done <- struct{}{}
				return
			case <-t.C:
				fn()
			}
		}
	}
	go every(relayEvery, func() {
		// Drain a burst without waiting for the next tick.
		for ctx.Err() == nil {
			n, err := outbox.Relay(ctx, batch, publish)
			if err != nil && ctx.Err() == nil {
				log.Printf("relay: %v", err)
			}
			if err != nil || n < batch {
				return
			}
		}
	})
	go every(sweepEvery, func() {
		now := time.Now()
		if err := engine.Store.Sweep(ctx, now); err != nil {
			log.Printf("sweep: %v", err)
		}
		// Recover READY orders that have no offer, oldest first.
		waiting, err := engine.Store.Waiting(ctx, now)
		if err != nil {
			log.Printf("sweep: %v", err)
		}
		for _, o := range waiting {
			if err := enqueue(o.ID, asynq.TaskID("sweep:"+o.ID)); err != nil {
				log.Printf("sweep: order %s: %v", o.ID, err)
			}
		}
	})

	return func() {
		cancel()
		<-done
		<-done
		server.Shutdown()
		_ = client.Close()
	}, nil
}
