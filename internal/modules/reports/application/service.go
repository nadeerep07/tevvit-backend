// Package application builds the owner's read-only reports: money collected and orders needing attention.
package application

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"
	_ "time/tzdata" // the production image has no timezone database
)

const (
	dayLayout       = "2006-01-02"
	defaultTimezone = "Asia/Dubai"
	// MaxRangeDays limits one report to a year.
	MaxRangeDays = 366
	// MaxPaymentRows limits the rows of one download.
	MaxPaymentRows = 10000
	// MaxAttentionItems limits the orders listed per reason; counts are always complete.
	MaxAttentionItems = 50

	quotationWaitingAfter = 24 * time.Hour
	notCollectedAfter     = 3 * 24 * time.Hour
)

// ErrInvalidInput marks a request the caller can correct.
var ErrInvalidInput = errors.New("invalid input")

// Money is an amount in integer minor units.
type Money struct {
	AmountMinor int64  `json:"amount_minor"`
	Currency    string `json:"currency"`
}

// Total is a sum of payments with how many there were.
type Total struct {
	Amount   Money `json:"amount"`
	Payments int   `json:"payments"`
}

// MethodTotal is the money received by one payment method.
type MethodTotal struct {
	Method string `json:"method"`
	Total
}

// DayTotal is the money received on one calendar day of the shop.
type DayTotal struct {
	Date string `json:"date"`
	Total
}

// PaymentRow is one payment for the download.
type PaymentRow struct {
	RecordedAt   time.Time `json:"recorded_at"`
	Date         string    `json:"date"`
	Time         string    `json:"time"`
	WorkOrderRef string    `json:"work_order_ref"`
	CustomerName string    `json:"customer_name"`
	ItemName     string    `json:"item_name"`
	Method       string    `json:"method"`
	Reference    string    `json:"reference"`
	Amount       Money     `json:"amount"`
}

// Outstanding is agreed money that has not been paid yet.
type Outstanding struct {
	Amount Money `json:"amount"`
	Orders int   `json:"orders"`
}

// SalesReport is money received, in the shop's own currency and timezone.
type SalesReport struct {
	From        string        `json:"from"`
	To          string        `json:"to"`
	Timezone    string        `json:"timezone"`
	Currency    string        `json:"currency"`
	Total       Total         `json:"total"`
	ByMethod    []MethodTotal `json:"by_method"`
	ByDay       []DayTotal    `json:"by_day"`
	Today       Total         `json:"today"`
	ThisWeek    Total         `json:"this_week"`
	ThisMonth   Total         `json:"this_month"`
	Outstanding Outstanding   `json:"outstanding"`
	// OtherCurrencyPayments counts payments in the period left out because they are in another currency.
	OtherCurrencyPayments int          `json:"other_currency_payments"`
	Payments              []PaymentRow `json:"payments,omitempty"`
	PaymentsTruncated     bool         `json:"payments_truncated"`
}

// SalesQuery carries half-open instants, already resolved in the shop's timezone.
type SalesQuery struct {
	From, Until                                 time.Time
	TodayStart, WeekStart, MonthStart, Tomorrow time.Time
	Timezone, Currency                          string
	PaymentRows                                 int
}

// SalesData is what the store returns; days without payments are absent.
type SalesData struct {
	ByMethod                   []MethodTotal
	ByDay                      []DayTotal
	Today, ThisWeek, ThisMonth Total
	Outstanding                Outstanding
	OtherCurrencyPayments      int
	Payments                   []PaymentRow
}

// Reasons an order needs attention. Each order has only the first that applies.
const (
	ReasonLate             = "LATE"
	ReasonQuotationWaiting = "QUOTATION_WAITING"
	ReasonNotCollected     = "NOT_COLLECTED"
	ReasonUnpaid           = "UNPAID"
)

// AttentionItem is one order someone should act on.
type AttentionItem struct {
	WorkOrderID   string    `json:"work_order_id"`
	ReferenceID   string    `json:"reference_id"`
	CustomerName  string    `json:"customer_name"`
	CustomerPhone string    `json:"customer_phone"`
	ItemName      string    `json:"item_name"`
	Status        string    `json:"status"`
	Reason        string    `json:"reason"`
	PromisedOn    *string   `json:"promised_on"`
	Since         time.Time `json:"since"`
	// Days late, or days waiting, depending on the reason.
	Days       int   `json:"days"`
	BalanceDue Money `json:"balance_due"`
}

// AttentionReport lists orders needing attention, most overdue first within each reason.
type AttentionReport struct {
	ActiveOrders int             `json:"active_orders"`
	Counts       map[string]int  `json:"counts"`
	Items        []AttentionItem `json:"items"`
}

// AttentionQuery carries the cut-offs for each reason.
type AttentionQuery struct {
	Today                             string
	QuotationsBefore, CollectedBefore time.Time
	LimitPerReason                    int
}

// ShopSettings are the organization values reports depend on.
type ShopSettings struct {
	Timezone string
	Currency string
}

// SettingsReader loads the shop's timezone and currency.
type SettingsReader func(ctx context.Context, organizationID string) (ShopSettings, error)

// Store reads report data inside the tenant's own schema.
type Store interface {
	Sales(ctx context.Context, organizationID string, q SalesQuery) (SalesData, error)
	NeedsAttention(ctx context.Context, organizationID string, q AttentionQuery) (AttentionReport, error)
}

// Service builds reports.
type Service struct {
	store    Store
	settings SettingsReader
	now      func() time.Time
}

// NewService constructs a reports service; now may be nil.
func NewService(store Store, settings SettingsReader, now func() time.Time) *Service {
	if now == nil {
		now = time.Now
	}
	return &Service{store: store, settings: settings, now: now}
}

func (s *Service) shop(ctx context.Context, orgID string) (*time.Location, ShopSettings, error) {
	set, err := s.settings(ctx, orgID)
	if err != nil {
		return nil, set, err
	}
	loc, err := time.LoadLocation(strings.TrimSpace(set.Timezone))
	if err != nil || strings.TrimSpace(set.Timezone) == "" {
		set.Timezone = defaultTimezone
		if loc, err = time.LoadLocation(defaultTimezone); err != nil {
			return nil, set, err
		}
	}
	set.Currency = strings.ToUpper(strings.TrimSpace(set.Currency))
	if set.Currency == "" {
		set.Currency = "AED"
	}
	return loc, set, nil
}

func startOfDay(t time.Time) time.Time {
	return time.Date(t.Year(), t.Month(), t.Day(), 0, 0, 0, 0, t.Location())
}

func parseDay(raw, field string, fallback time.Time) (time.Time, error) {
	if strings.TrimSpace(raw) == "" {
		return fallback, nil
	}
	d, err := time.ParseInLocation(dayLayout, strings.TrimSpace(raw), fallback.Location())
	if err != nil {
		return time.Time{}, fmt.Errorf("%w: %s must be a date like 2026-12-31", ErrInvalidInput, field)
	}
	return d, nil
}

// Sales reports money received from day from to day to, both included. Empty days mean this month so far.
func (s *Service) Sales(ctx context.Context, organizationID, from, to string, withPayments bool) (SalesReport, error) {
	loc, set, err := s.shop(ctx, organizationID)
	if err != nil {
		return SalesReport{}, err
	}
	today := startOfDay(s.now().In(loc))
	month := today.AddDate(0, 0, 1-today.Day())
	week := today.AddDate(0, 0, -((int(today.Weekday()) + 6) % 7)) // Monday
	start, err := parseDay(from, "from", month)
	if err != nil {
		return SalesReport{}, err
	}
	end, err := parseDay(to, "to", today)
	if err != nil {
		return SalesReport{}, err
	}
	if end.Before(start) {
		return SalesReport{}, fmt.Errorf("%w: the end date is before the start date", ErrInvalidInput)
	}
	if end.After(start.AddDate(0, 0, MaxRangeDays-1)) {
		return SalesReport{}, fmt.Errorf("%w: choose a period of one year or less", ErrInvalidInput)
	}

	q := SalesQuery{
		From: start, Until: end.AddDate(0, 0, 1),
		TodayStart: today, WeekStart: week, MonthStart: month, Tomorrow: today.AddDate(0, 0, 1),
		Timezone: set.Timezone, Currency: set.Currency,
	}
	if withPayments {
		q.PaymentRows = MaxPaymentRows + 1
	}
	data, err := s.store.Sales(ctx, organizationID, q)
	if err != nil {
		return SalesReport{}, err
	}

	zero := Total{Amount: Money{Currency: set.Currency}}
	rep := SalesReport{
		From: start.Format(dayLayout), To: end.Format(dayLayout),
		Timezone: set.Timezone, Currency: set.Currency,
		Total: zero, ByMethod: data.ByMethod, ByDay: []DayTotal{},
		Today: data.Today, ThisWeek: data.ThisWeek, ThisMonth: data.ThisMonth,
		Outstanding: data.Outstanding, OtherCurrencyPayments: data.OtherCurrencyPayments,
		Payments: data.Payments,
	}
	if rep.ByMethod == nil {
		rep.ByMethod = []MethodTotal{}
	}
	for _, m := range rep.ByMethod {
		rep.Total.Amount.AmountMinor += m.Amount.AmountMinor
		rep.Total.Payments += m.Payments
	}
	// Every day of the period appears, so a quiet day reads as zero and not as missing.
	byDay := make(map[string]Total, len(data.ByDay))
	for _, d := range data.ByDay {
		byDay[d.Date] = d.Total
	}
	for d := start; !d.After(end); d = d.AddDate(0, 0, 1) {
		key := d.Format(dayLayout)
		t, ok := byDay[key]
		if !ok {
			t = zero
		}
		rep.ByDay = append(rep.ByDay, DayTotal{Date: key, Total: t})
	}
	if len(rep.Payments) > MaxPaymentRows {
		rep.Payments = rep.Payments[:MaxPaymentRows]
		rep.PaymentsTruncated = true
	}
	for i := range rep.Payments {
		at := rep.Payments[i].RecordedAt.In(loc)
		rep.Payments[i].Date, rep.Payments[i].Time = at.Format(dayLayout), at.Format("15:04")
	}
	return rep, nil
}

// NeedsAttention lists late orders, unanswered quotations, uncollected items and unpaid balances.
func (s *Service) NeedsAttention(ctx context.Context, organizationID string) (AttentionReport, error) {
	loc, _, err := s.shop(ctx, organizationID)
	if err != nil {
		return AttentionReport{}, err
	}
	now := s.now().In(loc)
	today := now.Format(dayLayout)
	rep, err := s.store.NeedsAttention(ctx, organizationID, AttentionQuery{
		Today:            today,
		QuotationsBefore: now.Add(-quotationWaitingAfter),
		CollectedBefore:  now.Add(-notCollectedAfter),
		LimitPerReason:   MaxAttentionItems,
	})
	if err != nil {
		return AttentionReport{}, err
	}
	if rep.Items == nil {
		rep.Items = []AttentionItem{}
	}
	for i := range rep.Items {
		it := &rep.Items[i]
		it.Days = int(now.Sub(it.Since) / (24 * time.Hour))
		if it.Reason == ReasonLate && it.PromisedOn != nil {
			it.Days = calendarDays(*it.PromisedOn, today)
		}
	}
	return rep, nil
}

func calendarDays(from, to string) int {
	a, errA := time.Parse(dayLayout, from)
	b, errB := time.Parse(dayLayout, to)
	if errA != nil || errB != nil {
		return 0
	}
	return int(b.Sub(a) / (24 * time.Hour))
}
