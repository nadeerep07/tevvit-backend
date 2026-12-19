package application

import (
	"context"
	"errors"
	"testing"
	"time"
)

type fakeStore struct {
	sales SalesQuery
	att   AttentionQuery
	data  SalesData
	rep   AttentionReport
}

func (f *fakeStore) Sales(_ context.Context, _ string, q SalesQuery) (SalesData, error) {
	f.sales = q
	return f.data, nil
}

func (f *fakeStore) NeedsAttention(_ context.Context, _ string, q AttentionQuery) (AttentionReport, error) {
	f.att = q
	return f.rep, nil
}

func newTestService(store Store, tz string, now time.Time) *Service {
	return NewService(store, func(context.Context, string) (ShopSettings, error) {
		return ShopSettings{Timezone: tz, Currency: "aed"}, nil
	}, func() time.Time { return now })
}

func aed(minor int64, n int) Total {
	return Total{Amount: Money{AmountMinor: minor, Currency: "AED"}, Payments: n}
}

func TestSalesUsesTheShopsOwnDays(t *testing.T) {
	// 21:30 UTC on Saturday 19 December is already Sunday 01:30 in Dubai.
	store := &fakeStore{data: SalesData{
		ByMethod: []MethodTotal{{Method: "CASH", Total: aed(500, 2)}, {Method: "CARD", Total: aed(250, 1)}},
		ByDay:    []DayTotal{{Date: "2026-12-19", Total: aed(750, 3)}},
	}}
	rep, err := newTestService(store, "Asia/Dubai", time.Date(2026, 12, 19, 21, 30, 0, 0, time.UTC)).
		Sales(context.Background(), "org", "2026-12-18", "2026-12-20", false)
	if err != nil {
		t.Fatal(err)
	}
	for name, got := range map[string]time.Time{
		"2026-12-17T20:00:00Z": store.sales.From, "2026-12-20T20:00:00Z": store.sales.Until,
		"2026-12-19T20:00:00Z": store.sales.TodayStart, "2026-12-13T20:00:00Z": store.sales.WeekStart,
		"2026-11-30T20:00:00Z": store.sales.MonthStart,
	} {
		if got.UTC().Format(time.RFC3339) != name {
			t.Errorf("got %s, want %s", got.UTC().Format(time.RFC3339), name)
		}
	}
	if rep.Total != aed(750, 3) || rep.Currency != "AED" {
		t.Errorf("total = %+v", rep.Total)
	}
	if len(rep.ByDay) != 3 || rep.ByDay[0].Total != aed(0, 0) || rep.ByDay[1].Total != aed(750, 3) || rep.ByDay[2].Date != "2026-12-20" {
		t.Errorf("by day = %+v", rep.ByDay)
	}
	if store.sales.PaymentRows != 0 {
		t.Error("payments were read without being asked for")
	}
}

func TestSalesRejectsBadPeriods(t *testing.T) {
	svc := newTestService(&fakeStore{}, "", time.Date(2026, 12, 19, 8, 0, 0, 0, time.UTC))
	for _, p := range [][2]string{{"2026-12-19", "2026-12-18"}, {"19/12/2026", ""}, {"2025-01-01", "2026-12-01"}} {
		if _, err := svc.Sales(context.Background(), "org", p[0], p[1], false); !errors.Is(err, ErrInvalidInput) {
			t.Errorf("%v error = %v", p, err)
		}
	}
	rep, err := svc.Sales(context.Background(), "org", "", "", false)
	if err != nil || rep.From != "2026-12-01" || rep.To != "2026-12-19" || rep.Timezone != "Asia/Dubai" {
		t.Errorf("default period = %s to %s in %s (%v)", rep.From, rep.To, rep.Timezone, err)
	}
}

func TestSalesLimitsDownloadRows(t *testing.T) {
	store := &fakeStore{data: SalesData{Payments: make([]PaymentRow, MaxPaymentRows+1)}}
	rep, err := newTestService(store, "Asia/Dubai", time.Now()).Sales(context.Background(), "org", "", "", true)
	if err != nil || len(rep.Payments) != MaxPaymentRows || !rep.PaymentsTruncated {
		t.Errorf("rows = %d, truncated = %t, err = %v", len(rep.Payments), rep.PaymentsTruncated, err)
	}
}

func TestNeedsAttentionDays(t *testing.T) {
	promised := "2026-12-17"
	now := time.Date(2026, 12, 19, 21, 30, 0, 0, time.UTC)
	store := &fakeStore{rep: AttentionReport{Items: []AttentionItem{
		{Reason: ReasonLate, PromisedOn: &promised, Since: now.Add(-time.Hour)},
		{Reason: ReasonNotCollected, Since: now.Add(-100 * time.Hour)},
	}}}
	rep, err := newTestService(store, "Asia/Dubai", now).NeedsAttention(context.Background(), "org")
	if err != nil {
		t.Fatal(err)
	}
	if store.att.Today != "2026-12-20" {
		t.Errorf("today = %s, want the day in Dubai", store.att.Today)
	}
	if rep.Items[0].Days != 3 || rep.Items[1].Days != 4 {
		t.Errorf("days = %d, %d", rep.Items[0].Days, rep.Items[1].Days)
	}
}
