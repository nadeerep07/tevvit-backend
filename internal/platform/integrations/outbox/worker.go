package outbox

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"maps"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/tevvit/tevvit-backend/internal/platform/integrations"
)

const (
	DefaultBatchSize       = 25
	DefaultMaxAttempts     = 5
	DefaultBaseRetryDelay  = 5 * time.Second
	DefaultMaxRetryDelay   = 5 * time.Minute
	DefaultPollInterval    = 2 * time.Second
	maxBackoffShift        = 20
	suppressedChannelError = "notification channel disabled for organization"
)

// JobStatus tracks the durable processing lifecycle of an outbox notification job.
type JobStatus string

const (
	StatusPending        JobStatus = "PENDING"
	StatusProcessing     JobStatus = "PROCESSING"
	StatusSucceeded      JobStatus = "SUCCEEDED"
	StatusManualPrepared JobStatus = "MANUAL_PREPARED"
	StatusSuppressed     JobStatus = "SUPPRESSED"
	StatusDeadLettered   JobStatus = "DEAD_LETTERED"
)

// OutboxJob represents a durable, provider-independent outbound notification job.
type OutboxJob struct {
	ID                string
	OrganizationID    string
	EventType         integrations.BusinessEvent
	Channel           integrations.NotificationChannel
	WorkOrderID       string
	RecipientE164     string
	Payload           map[string]string
	IdempotencyKey    string
	Status            JobStatus
	AttemptCount      int
	MaxAttempts       int
	LastError         string
	NextAttemptAt     time.Time
	ProviderMessageID string
	ManualShareURL    string
	CreatedAt         time.Time
	UpdatedAt         time.Time
}

func cloneJob(job OutboxJob) OutboxJob {
	if job.Payload != nil {
		job.Payload = maps.Clone(job.Payload)
	}
	return job
}

// OutboxStore persists and claims durable notification outbox jobs outside business transactions.
type OutboxStore interface {
	// Enqueue persists a job if no job with the same IdempotencyKey exists.
	// Returns the stored job, inserted=true when newly created (false on duplicate), and any error.
	Enqueue(ctx context.Context, job OutboxJob) (OutboxJob, bool, error)
	// ClaimPending atomically claims up to limit PENDING jobs whose NextAttemptAt <= now
	// and transitions them to PROCESSING.
	ClaimPending(ctx context.Context, now time.Time, limit int) ([]OutboxJob, error)
	// Update persists changes to a job after a dispatch attempt.
	Update(ctx context.Context, job OutboxJob) error
	// Get retrieves a job by ID.
	Get(ctx context.Context, id string) (OutboxJob, bool, error)
}

// InMemoryOutboxStore is a thread-safe, in-memory OutboxStore implementation suitable for
// local development, worker bootstrap, and unit/integration testing.
type InMemoryOutboxStore struct {
	mu               sync.Mutex
	seq              uint64
	jobs             map[string]OutboxJob
	byIdempotencyKey map[string]string
}

// NewInMemoryOutboxStore constructs an empty InMemoryOutboxStore.
func NewInMemoryOutboxStore() *InMemoryOutboxStore {
	return &InMemoryOutboxStore{
		jobs:             make(map[string]OutboxJob),
		byIdempotencyKey: make(map[string]string),
	}
}

func (s *InMemoryOutboxStore) Enqueue(_ context.Context, job OutboxJob) (OutboxJob, bool, error) {
	if strings.TrimSpace(job.OrganizationID) == "" {
		return OutboxJob{}, false, errors.New("organization_id is required")
	}
	if strings.TrimSpace(job.IdempotencyKey) == "" {
		return OutboxJob{}, false, errors.New("idempotency_key is required")
	}
	if !job.EventType.IsValid() {
		return OutboxJob{}, false, fmt.Errorf("invalid event_type %q", job.EventType)
	}
	if !job.Channel.IsValid() {
		return OutboxJob{}, false, fmt.Errorf("invalid channel %q", job.Channel)
	}

	s.mu.Lock()
	defer s.mu.Unlock()

	if existingID, exists := s.byIdempotencyKey[job.IdempotencyKey]; exists {
		return cloneJob(s.jobs[existingID]), false, nil
	}

	now := time.Now().UTC()
	if strings.TrimSpace(job.ID) == "" {
		s.seq++
		job.ID = fmt.Sprintf("outbox_%d", s.seq)
	}
	if job.Status == "" {
		job.Status = StatusPending
	}
	if job.MaxAttempts <= 0 {
		job.MaxAttempts = DefaultMaxAttempts
	}
	if job.CreatedAt.IsZero() {
		job.CreatedAt = now
	}
	if job.UpdatedAt.IsZero() {
		job.UpdatedAt = now
	}
	if job.NextAttemptAt.IsZero() {
		job.NextAttemptAt = now
	}

	stored := cloneJob(job)
	s.jobs[stored.ID] = stored
	s.byIdempotencyKey[stored.IdempotencyKey] = stored.ID
	return cloneJob(stored), true, nil
}

func (s *InMemoryOutboxStore) ClaimPending(_ context.Context, now time.Time, limit int) ([]OutboxJob, error) {
	if limit <= 0 {
		limit = DefaultBatchSize
	}

	s.mu.Lock()
	defer s.mu.Unlock()

	due := make([]OutboxJob, 0, len(s.jobs))
	for _, j := range s.jobs {
		if j.Status == StatusPending && !j.NextAttemptAt.After(now) {
			due = append(due, j)
		}
	}

	sort.Slice(due, func(i, j int) bool {
		if !due[i].NextAttemptAt.Equal(due[j].NextAttemptAt) {
			return due[i].NextAttemptAt.Before(due[j].NextAttemptAt)
		}
		return due[i].ID < due[j].ID
	})

	if len(due) > limit {
		due = due[:limit]
	}

	claimed := make([]OutboxJob, 0, len(due))
	for _, j := range due {
		j.Status = StatusProcessing
		j.UpdatedAt = now.UTC()
		s.jobs[j.ID] = cloneJob(j)
		claimed = append(claimed, cloneJob(j))
	}
	return claimed, nil
}

func (s *InMemoryOutboxStore) Update(_ context.Context, job OutboxJob) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	if _, ok := s.jobs[job.ID]; !ok {
		return fmt.Errorf("outbox job %q not found", job.ID)
	}
	s.jobs[job.ID] = cloneJob(job)
	return nil
}

func (s *InMemoryOutboxStore) Get(_ context.Context, id string) (OutboxJob, bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	j, ok := s.jobs[id]
	if !ok {
		return OutboxJob{}, false, nil
	}
	return cloneJob(j), true, nil
}

// ChannelEnabledFunc determines whether a notification channel is enabled for a given organization.
type ChannelEnabledFunc func(ctx context.Context, organizationID string, channel integrations.NotificationChannel) bool

// WorkerConfig configures polling, retries, and observability for the outbox notification worker.
type WorkerConfig struct {
	BatchSize          int
	DefaultMaxAttempts int
	BaseRetryDelay     time.Duration
	MaxRetryDelay      time.Duration
	PollInterval       time.Duration
	Logger             *slog.Logger
	Now                func() time.Time
	ChannelEnabled     ChannelEnabledFunc
}

// ProcessSummary summarizes the outcomes of a single ProcessPending batch.
type ProcessSummary struct {
	Claimed        int
	Succeeded      int
	ManualPrepared int
	Suppressed     int
	Retried        int
	DeadLettered   int
}

// Worker processes durable notification outbox jobs asynchronously outside domain DB transactions.
// Provider failures are isolated to the individual job via exponential backoff and dead-lettering
// so core work-order operations are never impacted.
type Worker struct {
	store      OutboxStore
	dispatcher integrations.NotificationDispatcher
	cfg        WorkerConfig
}

// NewWorker constructs a Worker wired to an OutboxStore and a channel dispatcher (typically *integrations.ChannelRouterDispatcher).
func NewWorker(store OutboxStore, dispatcher integrations.NotificationDispatcher, cfg WorkerConfig) (*Worker, error) {
	if store == nil {
		return nil, errors.New("outbox store must not be nil")
	}
	if dispatcher == nil {
		return nil, errors.New("notification dispatcher must not be nil")
	}
	if cfg.BatchSize <= 0 {
		cfg.BatchSize = DefaultBatchSize
	}
	if cfg.DefaultMaxAttempts <= 0 {
		cfg.DefaultMaxAttempts = DefaultMaxAttempts
	}
	if cfg.BaseRetryDelay <= 0 {
		cfg.BaseRetryDelay = DefaultBaseRetryDelay
	}
	if cfg.MaxRetryDelay <= 0 {
		cfg.MaxRetryDelay = DefaultMaxRetryDelay
	}
	if cfg.MaxRetryDelay < cfg.BaseRetryDelay {
		cfg.MaxRetryDelay = cfg.BaseRetryDelay
	}
	if cfg.PollInterval <= 0 {
		cfg.PollInterval = DefaultPollInterval
	}
	if cfg.Logger == nil {
		cfg.Logger = slog.Default()
	}
	if cfg.Now == nil {
		cfg.Now = time.Now
	}

	return &Worker{
		store:      store,
		dispatcher: dispatcher,
		cfg:        cfg,
	}, nil
}

// ProcessPending claims due jobs and dispatches each one independently.
// Provider errors are recorded on the job and retried or dead-lettered; they do not abort the batch.
func (w *Worker) ProcessPending(ctx context.Context) (ProcessSummary, error) {
	now := w.cfg.Now().UTC()
	jobs, err := w.store.ClaimPending(ctx, now, w.cfg.BatchSize)
	if err != nil {
		return ProcessSummary{}, fmt.Errorf("claim pending outbox jobs: %w", err)
	}

	summary := ProcessSummary{Claimed: len(jobs)}
	for i, job := range jobs {
		if ctx.Err() != nil {
			w.release(context.WithoutCancel(ctx), jobs[i:])
			return summary, ctx.Err()
		}
		// A stop request does not interrupt a message that is being sent: its result must be saved,
		// or the customer would get it twice.
		w.processJob(context.WithoutCancel(ctx), job, &summary)
	}
	return summary, nil
}

// release gives claimed jobs back when the worker stops before sending them.
func (w *Worker) release(ctx context.Context, jobs []OutboxJob) {
	for _, job := range jobs {
		job.Status = StatusPending
		job.UpdatedAt = w.cfg.Now().UTC()
		if err := w.store.Update(ctx, job); err != nil {
			w.cfg.Logger.Error("failed to release outbox job", "job_id", job.ID, "error", err)
		}
	}
}

func (w *Worker) processJob(ctx context.Context, job OutboxJob, summary *ProcessSummary) {
	now := w.cfg.Now().UTC()

	if w.cfg.ChannelEnabled != nil && !w.cfg.ChannelEnabled(ctx, job.OrganizationID, job.Channel) {
		job.Status = StatusSuppressed
		job.LastError = suppressedChannelError
		job.UpdatedAt = now
		if err := w.store.Update(ctx, job); err != nil {
			w.cfg.Logger.Error("failed to persist suppressed outbox job",
				"job_id", job.ID,
				"organization_id", job.OrganizationID,
				"channel", job.Channel,
				"error", err,
			)
			return
		}
		summary.Suppressed++
		w.cfg.Logger.Info("notification suppressed because channel is disabled",
			"job_id", job.ID,
			"organization_id", job.OrganizationID,
			"channel", job.Channel,
			"event_type", job.EventType,
		)
		return
	}

	req := buildNotificationRequest(job)
	started := w.cfg.Now()
	res, err := w.dispatcher.Dispatch(ctx, req)
	if err != nil {
		w.handleDispatchFailure(ctx, job, err, summary)
		return
	}

	job.AttemptCount++
	job.LastError = ""
	job.UpdatedAt = w.cfg.Now().UTC()

	if res.Status == integrations.DeliveryStatusManualPrepared {
		job.Status = StatusManualPrepared
		job.ManualShareURL = res.ManualShareURL
		if updateErr := w.store.Update(ctx, job); updateErr != nil {
			w.cfg.Logger.Error("failed to persist manual_prepared outbox job", "job_id", job.ID, "error", updateErr)
			return
		}
		summary.ManualPrepared++
		return
	}

	job.Status = StatusSucceeded
	job.ProviderMessageID = res.ProviderMessageID
	if updateErr := w.store.Update(ctx, job); updateErr != nil {
		w.cfg.Logger.Error("failed to persist succeeded outbox job", "job_id", job.ID, "error", updateErr)
		return
	}
	summary.Succeeded++
	// Shows whether a slow message waited here or at the provider.
	w.cfg.Logger.Info("notification accepted by provider",
		"job_id", job.ID,
		"event_type", job.EventType,
		"attempt", job.AttemptCount,
		"waited_ms", started.Sub(job.NextAttemptAt).Milliseconds(),
		"request_ms", w.cfg.Now().Sub(started).Milliseconds(),
	)
}

func (w *Worker) handleDispatchFailure(ctx context.Context, job OutboxJob, dispatchErr error, summary *ProcessSummary) {
	now := w.cfg.Now().UTC()
	job.AttemptCount++
	job.LastError = dispatchErr.Error()
	job.UpdatedAt = now

	maxAttempts := job.MaxAttempts
	if maxAttempts <= 0 {
		maxAttempts = w.cfg.DefaultMaxAttempts
	}

	if job.AttemptCount >= maxAttempts {
		job.Status = StatusDeadLettered
		if err := w.store.Update(ctx, job); err != nil {
			w.cfg.Logger.Error("failed to persist dead-lettered outbox job", "job_id", job.ID, "error", err)
			return
		}
		summary.DeadLettered++
		w.cfg.Logger.Error("outbox notification dead-lettered after max attempts",
			"job_id", job.ID,
			"organization_id", job.OrganizationID,
			"channel", job.Channel,
			"event_type", job.EventType,
			"attempts", job.AttemptCount,
			"error", dispatchErr,
		)
		return
	}

	delay := w.computeBackoff(job.AttemptCount)
	job.Status = StatusPending
	job.NextAttemptAt = now.Add(delay)
	if err := w.store.Update(ctx, job); err != nil {
		w.cfg.Logger.Error("failed to reschedule outbox job", "job_id", job.ID, "error", err)
		return
	}
	summary.Retried++
	w.cfg.Logger.Warn("outbox notification dispatch failed; scheduled retry",
		"job_id", job.ID,
		"organization_id", job.OrganizationID,
		"channel", job.Channel,
		"attempt", job.AttemptCount,
		"max_attempts", maxAttempts,
		"next_attempt_at", job.NextAttemptAt.Format(time.RFC3339),
		"error", dispatchErr,
	)
}

func (w *Worker) computeBackoff(attempt int) time.Duration {
	if attempt <= 1 {
		return w.cfg.BaseRetryDelay
	}
	shift := attempt - 1
	if shift > maxBackoffShift {
		shift = maxBackoffShift
	}
	delay := w.cfg.BaseRetryDelay << shift
	if delay <= 0 || delay > w.cfg.MaxRetryDelay {
		return w.cfg.MaxRetryDelay
	}
	return delay
}

// Run polls and processes outbox jobs until ctx is canceled.
func (w *Worker) Run(ctx context.Context) error {
	ticker := time.NewTicker(w.cfg.PollInterval)
	defer ticker.Stop()

	for {
		if _, err := w.ProcessPending(ctx); err != nil && !errors.Is(err, context.Canceled) && !errors.Is(err, context.DeadlineExceeded) {
			w.cfg.Logger.Error("outbox worker poll iteration failed", "error", err)
		}

		select {
		case <-ctx.Done():
			return nil
		case <-ticker.C:
		}
	}
}

func buildNotificationRequest(job OutboxJob) integrations.NotificationRequest {
	params := maps.Clone(job.Payload)
	var quoteVersion int
	if rawVer := strings.TrimSpace(job.Payload["quotation_version"]); rawVer != "" {
		if v, err := strconv.Atoi(rawVer); err == nil {
			quoteVersion = v
		}
	}
	return integrations.NotificationRequest{
		OrganizationID:   job.OrganizationID,
		Channel:          job.Channel,
		Event:            job.EventType,
		Recipient:        job.RecipientE164,
		IdempotencyKey:   job.IdempotencyKey,
		ShopName:         job.Payload["shop_name"],
		WorkOrderRef:     job.Payload["work_order_ref"],
		QuotationID:      job.Payload["quotation_id"],
		QuotationVersion: quoteVersion,
		TrackingURL:      job.Payload["tracking_url"],
		TemplateName:     job.Payload["template_name"],
		MessageSummary:   job.Payload["message_summary"],
		Parameters:       params,
	}
}
