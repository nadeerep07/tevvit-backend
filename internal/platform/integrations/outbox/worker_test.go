package outbox

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/tevvit/tevvit-backend/internal/platform/integrations"
)

type funcDispatcher func(ctx context.Context, req integrations.NotificationRequest) (integrations.NotificationDispatchResult, error)

func (f funcDispatcher) Dispatch(ctx context.Context, req integrations.NotificationRequest) (integrations.NotificationDispatchResult, error) {
	return f(ctx, req)
}

func silentLogger() *slog.Logger {
	return slog.New(slog.NewJSONHandler(io.Discard, nil))
}

func TestWorkerExponentialBackoffAndRecovery(t *testing.T) {
	store := NewInMemoryOutboxStore()
	now := time.Date(2026, 12, 11, 10, 0, 0, 0, time.UTC)

	var calls atomic.Int32
	router := integrations.NewChannelRouterDispatcher(map[integrations.NotificationChannel]integrations.NotificationDispatcher{
		integrations.ChannelWhatsAppCloudAPI: funcDispatcher(func(_ context.Context, req integrations.NotificationRequest) (integrations.NotificationDispatchResult, error) {
			n := calls.Add(1)
			if n <= 2 {
				return integrations.NotificationDispatchResult{}, errors.New("provider temporary 503")
			}
			return integrations.NotificationDispatchResult{
				Channel:           req.Channel,
				Status:            integrations.DeliveryStatusSent,
				ProviderMessageID: "wamid.recovered.123",
			}, nil
		}),
	})

	worker, err := NewWorker(store, router, WorkerConfig{
		BaseRetryDelay:     5 * time.Second,
		MaxRetryDelay:      30 * time.Second,
		DefaultMaxAttempts: 5,
		Logger:             silentLogger(),
		Now:                func() time.Time { return now },
	})
	if err != nil {
		t.Fatalf("NewWorker failed: %v", err)
	}

	job, inserted, err := store.Enqueue(context.Background(), OutboxJob{
		OrganizationID: "org-1",
		EventType:      integrations.EventWorkOrderReceived,
		Channel:        integrations.ChannelWhatsAppCloudAPI,
		WorkOrderID:    "wo-100",
		RecipientE164:  "+971501234567",
		IdempotencyKey: "wo-100:received",
		NextAttemptAt:  now,
	})
	if err != nil || !inserted {
		t.Fatalf("Enqueue failed: inserted=%v err=%v", inserted, err)
	}

	// Attempt 1 fails -> backoff 5s.
	sum, err := worker.ProcessPending(context.Background())
	if err != nil {
		t.Fatalf("ProcessPending(1) failed: %v", err)
	}
	if sum.Retried != 1 {
		t.Fatalf("expected 1 retried, got %+v", sum)
	}
	got, _, _ := store.Get(context.Background(), job.ID)
	if got.Status != StatusPending || got.AttemptCount != 1 || !got.NextAttemptAt.Equal(now.Add(5*time.Second)) {
		t.Fatalf("unexpected job state after attempt 1: %+v", got)
	}

	// Before backoff elapses, nothing is claimed.
	now = now.Add(4 * time.Second)
	sum, _ = worker.ProcessPending(context.Background())
	if sum.Claimed != 0 {
		t.Fatalf("expected 0 claimed before backoff elapsed, got %+v", sum)
	}

	// Attempt 2 fails -> backoff 10s (5s << 1).
	now = now.Add(1 * time.Second)
	sum, _ = worker.ProcessPending(context.Background())
	if sum.Retried != 1 {
		t.Fatalf("expected 1 retried on attempt 2, got %+v", sum)
	}
	got, _, _ = store.Get(context.Background(), job.ID)
	if got.AttemptCount != 2 || !got.NextAttemptAt.Equal(now.Add(10*time.Second)) {
		t.Fatalf("unexpected job state after attempt 2: %+v", got)
	}

	// Attempt 3 succeeds.
	now = now.Add(10 * time.Second)
	sum, _ = worker.ProcessPending(context.Background())
	if sum.Succeeded != 1 {
		t.Fatalf("expected 1 succeeded on attempt 3, got %+v", sum)
	}
	got, _, _ = store.Get(context.Background(), job.ID)
	if got.Status != StatusSucceeded || got.ProviderMessageID != "wamid.recovered.123" || got.LastError != "" {
		t.Fatalf("unexpected final succeeded job: %+v", got)
	}
}

func TestWorkerDeadLetteringAndFailureIsolation(t *testing.T) {
	store := NewInMemoryOutboxStore()
	now := time.Date(2026, 12, 11, 10, 0, 0, 0, time.UTC)

	router := integrations.NewChannelRouterDispatcher(map[integrations.NotificationChannel]integrations.NotificationDispatcher{
		integrations.ChannelWhatsAppCloudAPI: funcDispatcher(func(_ context.Context, req integrations.NotificationRequest) (integrations.NotificationDispatchResult, error) {
			if req.OrganizationID == "org-failing" {
				return integrations.NotificationDispatchResult{}, errors.New("meta graph api 500")
			}
			return integrations.NotificationDispatchResult{
				Channel:           req.Channel,
				Status:            integrations.DeliveryStatusSent,
				ProviderMessageID: "wamid.ok",
			}, nil
		}),
	})

	worker, err := NewWorker(store, router, WorkerConfig{
		BaseRetryDelay:     1 * time.Second,
		DefaultMaxAttempts: 2,
		Logger:             silentLogger(),
		Now:                func() time.Time { return now },
	})
	if err != nil {
		t.Fatalf("NewWorker failed: %v", err)
	}

	badJob, _, err := store.Enqueue(context.Background(), OutboxJob{
		OrganizationID: "org-failing",
		EventType:      integrations.EventQuotationReady,
		Channel:        integrations.ChannelWhatsAppCloudAPI,
		WorkOrderID:    "wo-bad",
		RecipientE164:  "+971501111111",
		IdempotencyKey: "wo-bad:quote",
		MaxAttempts:    2,
		NextAttemptAt:  now,
	})
	if err != nil {
		t.Fatalf("Enqueue badJob failed: %v", err)
	}
	goodJob, _, err := store.Enqueue(context.Background(), OutboxJob{
		OrganizationID: "org-healthy",
		EventType:      integrations.EventReadyForCollection,
		Channel:        integrations.ChannelWhatsAppCloudAPI,
		WorkOrderID:    "wo-good",
		RecipientE164:  "+971502222222",
		IdempotencyKey: "wo-good:ready",
		MaxAttempts:    2,
		NextAttemptAt:  now,
	})
	if err != nil {
		t.Fatalf("Enqueue goodJob failed: %v", err)
	}

	// Pass 1: badJob retried, goodJob succeeds in the same batch (failure isolation!).
	sum1, err := worker.ProcessPending(context.Background())
	if err != nil {
		t.Fatalf("ProcessPending(1) failed: %v", err)
	}
	if sum1.Claimed != 2 || sum1.Succeeded != 1 || sum1.Retried != 1 {
		t.Fatalf("unexpected pass 1 summary: %+v", sum1)
	}
	gotGood, _, _ := store.Get(context.Background(), goodJob.ID)
	if gotGood.Status != StatusSucceeded {
		t.Fatalf("expected goodJob SUCCEEDED, got %+v", gotGood)
	}

	// Pass 2: badJob hits MaxAttempts=2 and is dead-lettered.
	now = now.Add(2 * time.Second)
	sum2, err := worker.ProcessPending(context.Background())
	if err != nil {
		t.Fatalf("ProcessPending(2) failed: %v", err)
	}
	if sum2.DeadLettered != 1 {
		t.Fatalf("expected 1 dead-lettered, got %+v", sum2)
	}
	gotBad, _, _ := store.Get(context.Background(), badJob.ID)
	if gotBad.Status != StatusDeadLettered || gotBad.AttemptCount != 2 || !strings.Contains(gotBad.LastError, "meta graph api 500") {
		t.Fatalf("unexpected dead-lettered job: %+v", gotBad)
	}
}

func TestWorkerIdempotentDelivery(t *testing.T) {
	store := NewInMemoryOutboxStore()
	now := time.Date(2026, 12, 11, 10, 0, 0, 0, time.UTC)

	var dispatchCount atomic.Int32
	router := integrations.NewChannelRouterDispatcher(map[integrations.NotificationChannel]integrations.NotificationDispatcher{
		integrations.ChannelWhatsAppCloudAPI: funcDispatcher(func(_ context.Context, req integrations.NotificationRequest) (integrations.NotificationDispatchResult, error) {
			dispatchCount.Add(1)
			return integrations.NotificationDispatchResult{
				Channel:           req.Channel,
				Status:            integrations.DeliveryStatusSent,
				ProviderMessageID: "wamid.idem.1",
			}, nil
		}),
	})

	worker, err := NewWorker(store, router, WorkerConfig{
		Logger: silentLogger(),
		Now:    func() time.Time { return now },
	})
	if err != nil {
		t.Fatalf("NewWorker failed: %v", err)
	}

	jobReq := OutboxJob{
		OrganizationID: "org-1",
		EventType:      integrations.EventDelivered,
		Channel:        integrations.ChannelWhatsAppCloudAPI,
		WorkOrderID:    "wo-55",
		RecipientE164:  "+971509999999",
		IdempotencyKey: "org-1:wo-55:delivered",
		NextAttemptAt:  now,
	}

	j1, inserted1, err := store.Enqueue(context.Background(), jobReq)
	if err != nil || !inserted1 {
		t.Fatalf("first Enqueue failed: inserted=%v err=%v", inserted1, err)
	}
	j2, inserted2, err := store.Enqueue(context.Background(), jobReq)
	if err != nil || inserted2 {
		t.Fatalf("duplicate Enqueue should be ignored: inserted=%v err=%v", inserted2, err)
	}
	if j1.ID != j2.ID {
		t.Fatalf("expected same job ID on duplicate enqueue, got %q vs %q", j1.ID, j2.ID)
	}

	sum, err := worker.ProcessPending(context.Background())
	if err != nil {
		t.Fatalf("ProcessPending failed: %v", err)
	}
	if sum.Succeeded != 1 || dispatchCount.Load() != 1 {
		t.Fatalf("expected exactly 1 dispatch, got summary=%+v count=%d", sum, dispatchCount.Load())
	}
}

func TestWorkerDisabledChannelSuppression(t *testing.T) {
	store := NewInMemoryOutboxStore()
	now := time.Date(2026, 12, 11, 10, 0, 0, 0, time.UTC)

	var called atomic.Bool
	router := integrations.NewChannelRouterDispatcher(map[integrations.NotificationChannel]integrations.NotificationDispatcher{
		integrations.ChannelWhatsAppCloudAPI: funcDispatcher(func(_ context.Context, _ integrations.NotificationRequest) (integrations.NotificationDispatchResult, error) {
			called.Store(true)
			return integrations.NotificationDispatchResult{}, nil
		}),
	})

	worker, err := NewWorker(store, router, WorkerConfig{
		Logger: silentLogger(),
		Now:    func() time.Time { return now },
		ChannelEnabled: func(_ context.Context, orgID string, ch integrations.NotificationChannel) bool {
			return !(orgID == "org-no-wa" && ch == integrations.ChannelWhatsAppCloudAPI)
		},
	})
	if err != nil {
		t.Fatalf("NewWorker failed: %v", err)
	}

	job, _, err := store.Enqueue(context.Background(), OutboxJob{
		OrganizationID: "org-no-wa",
		EventType:      integrations.EventWorkOrderReceived,
		Channel:        integrations.ChannelWhatsAppCloudAPI,
		WorkOrderID:    "wo-77",
		RecipientE164:  "+971503333333",
		IdempotencyKey: "wo-77:received",
		NextAttemptAt:  now,
	})
	if err != nil {
		t.Fatalf("Enqueue failed: %v", err)
	}

	sum, err := worker.ProcessPending(context.Background())
	if err != nil {
		t.Fatalf("ProcessPending failed: %v", err)
	}
	if sum.Suppressed != 1 || called.Load() {
		t.Fatalf("expected job suppressed without calling dispatcher, summary=%+v called=%v", sum, called.Load())
	}
	got, _, _ := store.Get(context.Background(), job.ID)
	if got.Status != StatusSuppressed {
		t.Fatalf("expected StatusSuppressed, got %+v", got)
	}
}

func TestWorkerManualSharePreparedHandling(t *testing.T) {
	store := NewInMemoryOutboxStore()
	now := time.Date(2026, 12, 11, 10, 0, 0, 0, time.UTC)

	router := integrations.NewChannelRouterDispatcher(map[integrations.NotificationChannel]integrations.NotificationDispatcher{
		integrations.ChannelWhatsAppManualShare: integrations.ManualWhatsAppShareBuilder{
			Now: func() time.Time { return now },
		},
	})

	worker, err := NewWorker(store, router, WorkerConfig{
		Logger: silentLogger(),
		Now:    func() time.Time { return now },
	})
	if err != nil {
		t.Fatalf("NewWorker failed: %v", err)
	}

	job, _, err := store.Enqueue(context.Background(), OutboxJob{
		OrganizationID: "org-shop",
		EventType:      integrations.EventReadyForCollection,
		Channel:        integrations.ChannelWhatsAppManualShare,
		WorkOrderID:    "wo-88",
		RecipientE164:  "+971 50 444 5555",
		IdempotencyKey: "wo-88:manual",
		Payload: map[string]string{
			"shop_name":      "Apex Repairs",
			"work_order_ref": "WO-2026-0088",
			"tracking_url":   "https://track.tevvit.com/t/abc",
		},
		NextAttemptAt: now,
	})
	if err != nil {
		t.Fatalf("Enqueue failed: %v", err)
	}

	sum, err := worker.ProcessPending(context.Background())
	if err != nil {
		t.Fatalf("ProcessPending failed: %v", err)
	}
	if sum.ManualPrepared != 1 {
		t.Fatalf("expected 1 manual_prepared, got %+v", sum)
	}

	got, _, _ := store.Get(context.Background(), job.ID)
	if got.Status != StatusManualPrepared {
		t.Fatalf("expected StatusManualPrepared, got %+v", got)
	}
	if !strings.HasPrefix(got.ManualShareURL, "https://wa.me/971504445555?text=") {
		t.Fatalf("unexpected ManualShareURL: %q", got.ManualShareURL)
	}
}

func TestWorkerRunGracefulShutdown(t *testing.T) {
	store := NewInMemoryOutboxStore()
	router := integrations.NewChannelRouterDispatcher(nil)
	worker, err := NewWorker(store, router, WorkerConfig{
		PollInterval: 10 * time.Millisecond,
		Logger:       silentLogger(),
	})
	if err != nil {
		t.Fatalf("NewWorker failed: %v", err)
	}

	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() {
		done <- worker.Run(ctx)
	}()

	time.Sleep(25 * time.Millisecond)
	cancel()

	select {
	case runErr := <-done:
		if runErr != nil {
			t.Fatalf("expected nil on graceful shutdown, got: %v", runErr)
		}
	case <-time.After(1 * time.Second):
		t.Fatal("worker.Run did not exit promptly after context cancel")
	}
}
