// Package platformops holds the HQ control-plane read models (overview, cross-shop invoices,
// system health) and HQ announcements shown to shops.
package platformops

import (
	"context"
	"errors"
	"time"
)

var (
	// ErrInvalidInput is returned for bad announcement or filter input.
	ErrInvalidInput = errors.New("invalid input")
	// ErrNotFound is returned when an announcement does not exist or already ended.
	ErrNotFound = errors.New("not found")
)

// CountByKey is a labelled count.
type CountByKey struct {
	Key   string `json:"key"`
	Count int    `json:"count"`
}

// MoneyByCurrency keeps amounts per ISO currency; currencies are never mixed.
type MoneyByCurrency struct {
	Currency       string `json:"currency"`
	AmountMinor    int64  `json:"amount_minor"`
	SecondaryMinor int64  `json:"secondary_minor,omitempty"`
	Count          int    `json:"count,omitempty"`
}

// OrgRef is a short shop reference.
type OrgRef struct {
	ID           string     `json:"id"`
	BusinessName string     `json:"business_name"`
	Status       string     `json:"status"`
	Detail       string     `json:"detail,omitempty"`
	At           *time.Time `json:"at,omitempty"`
}

// ShopUsage is per-shop activity for the overview.
type ShopUsage struct {
	OrganizationID string `json:"organization_id"`
	BusinessName   string `json:"business_name"`
	WorkOrders30d  int    `json:"work_orders_30d"`
	ActiveStaff    int    `json:"active_staff"`
}

// Overview is the HQ home page.
type Overview struct {
	Organizations struct {
		Total              int `json:"total"`
		Active             int `json:"active"`
		Provisioning       int `json:"provisioning"`
		Suspended          int `json:"suspended"`
		Archived           int `json:"archived"`
		ProvisioningFailed int `json:"provisioning_failed"`
		New30d             int `json:"new_30d"`
	} `json:"organizations"`
	SubscriptionStatus []CountByKey `json:"subscription_status"`
	// MRR: monthly value of current agreements in ACTIVE, PAYMENT_DUE or GRACE_PERIOD.
	MRR []MoneyByCurrency `json:"mrr"`
	// Outstanding balance per currency; SecondaryMinor is the overdue part, Count the overdue invoices.
	Receivables           []MoneyByCurrency `json:"receivables"`
	PaymentReportsPending int               `json:"payment_reports_pending"`
	EndingSoon            []OrgRef          `json:"ending_soon"`
	NeedsAttention        []OrgRef          `json:"needs_attention"`
	RecentOrganizations   []OrgRef          `json:"recent_organizations"`
	TopShops              []ShopUsage       `json:"top_shops"`
	GeneratedAt           time.Time         `json:"generated_at"`
}

// InvoiceFilter narrows the cross-shop invoice list.
type InvoiceFilter struct {
	Status         string // "", a status, or "OVERDUE" (past due with balance) or "OPEN" (balance > 0)
	OrganizationID string
	Query          string // invoice number or business name, case-insensitive
	Limit          int
	BeforeCreated  *time.Time
	BeforeID       string
}

// InvoiceRow is one invoice in the cross-shop list.
type InvoiceRow struct {
	ID             string     `json:"id"`
	InvoiceNumber  string     `json:"invoice_number"`
	OrganizationID string     `json:"organization_id"`
	BusinessName   string     `json:"business_name"`
	InvoiceType    string     `json:"invoice_type"`
	Currency       string     `json:"currency"`
	TotalMinor     int64      `json:"total_minor"`
	PaidMinor      int64      `json:"paid_minor"`
	CreditedMinor  int64      `json:"credited_minor"`
	BalanceMinor   int64      `json:"balance_due_minor"`
	Status         string     `json:"status"`
	Overdue        bool       `json:"overdue"`
	IssuedAt       *time.Time `json:"issued_at,omitempty"`
	DueAt          *time.Time `json:"due_at,omitempty"`
	CreatedAt      time.Time  `json:"created_at"`
}

// OutboxProblem is one failed or stuck customer message.
type OutboxProblem struct {
	OrganizationID string    `json:"organization_id"`
	BusinessName   string    `json:"business_name"`
	ID             string    `json:"id"`
	EventType      string    `json:"event_type"`
	Channel        string    `json:"channel"`
	Status         string    `json:"status"`
	Attempts       int       `json:"attempts"`
	LastError      string    `json:"last_error,omitempty"`
	UpdatedAt      time.Time `json:"updated_at"`
}

// Health is the HQ system health page. Data the database cannot provide (version,
// providers) is filled in by the HTTP layer.
type Health struct {
	DatabaseOK        bool            `json:"database_ok"`
	DatabaseLatencyMS int64           `json:"database_latency_ms"`
	PlatformMigration int64           `json:"platform_migration_version"`
	TenantVersions    []CountByKey    `json:"tenant_schema_versions"`
	Outbox            []CountByKey    `json:"outbox_status"`
	StuckPending      int             `json:"stuck_pending"`
	AwaitingReview    int             `json:"awaiting_review"`
	Problems          []OutboxProblem `json:"problems"`
	ShopsChecked      int             `json:"shops_checked"`
	ShopsFailed       int             `json:"shops_failed"`
	ProvisioningFails []OrgRef        `json:"provisioning_failures"`
	CheckedAt         time.Time       `json:"checked_at"`
}

// Announcement is a notice from HQ to shops.
type Announcement struct {
	ID             string     `json:"id"`
	Title          string     `json:"title"`
	Body           string     `json:"body"`
	Severity       string     `json:"severity"`
	OrganizationID string     `json:"organization_id,omitempty"`
	BusinessName   string     `json:"business_name,omitempty"`
	StartsAt       time.Time  `json:"starts_at"`
	EndsAt         *time.Time `json:"ends_at,omitempty"`
	CreatedAt      time.Time  `json:"created_at"`
	EndedAt        *time.Time `json:"ended_at,omitempty"`
	Live           bool       `json:"live"`
}

// NewAnnouncement is the create input.
type NewAnnouncement struct {
	Title          string
	Body           string
	Severity       string
	OrganizationID string
	StartsAt       time.Time
	EndsAt         *time.Time
	CreatedBy      string
}

// Store is implemented by the Postgres repository.
type Store interface {
	Overview(ctx context.Context, now time.Time) (Overview, error)
	ListInvoices(ctx context.Context, f InvoiceFilter, now time.Time) ([]InvoiceRow, error)
	Health(ctx context.Context, now time.Time) (Health, error)
	ListAnnouncements(ctx context.Context, includeEnded bool, now time.Time) ([]Announcement, error)
	CreateAnnouncement(ctx context.Context, in NewAnnouncement) (Announcement, error)
	EndAnnouncement(ctx context.Context, id, actorUserID string, now time.Time) (Announcement, error)
	LiveAnnouncementsFor(ctx context.Context, organizationID string, now time.Time) ([]Announcement, error)
}
