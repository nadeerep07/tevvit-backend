package domain

import (
	"errors"
	"testing"
	"time"
)

func TestMergeProgress_LifecycleAndIdempotency(t *testing.T) {
	t0 := time.Date(2026, 12, 10, 12, 0, 0, 0, time.UTC)
	p1, err := MergeProgress(nil, UpsertInput{
		UserID:              "user-1",
		OrganizationID:      "org-a",
		AppID:               "shop_web",
		TourID:              "shop.introduction",
		TourVersion:         1,
		Status:              StatusInProgress,
		LastCompletedStepID: "dashboard.overview",
		Now:                 t0,
	})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if p1.StartedAt == nil || !p1.StartedAt.Equal(t0) {
		t.Fatalf("expected StartedAt=%v, got %v", t0, p1.StartedAt)
	}

	t1 := t0.Add(2 * time.Minute)
	p2, err := MergeProgress(&p1, UpsertInput{
		UserID:              "user-1",
		OrganizationID:      "org-a",
		AppID:               "shop_web",
		TourID:              "shop.introduction",
		TourVersion:         1,
		Status:              StatusCompleted,
		LastCompletedStepID: "workorders.create",
		Now:                 t1,
	})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if !p2.StartedAt.Equal(t0) {
		t.Errorf("StartedAt should be preserved: got %v, want %v", p2.StartedAt, t0)
	}
	if p2.CompletedAt == nil || !p2.CompletedAt.Equal(t1) {
		t.Errorf("expected CompletedAt=%v, got %v", t1, p2.CompletedAt)
	}

	// Idempotent duplicate completion should preserve original CompletedAt
	t2 := t1.Add(1 * time.Minute)
	p3, err := MergeProgress(&p2, UpsertInput{
		UserID:         "user-1",
		OrganizationID: "org-a",
		AppID:          "shop_web",
		TourID:         "shop.introduction",
		TourVersion:    1,
		Status:         StatusCompleted,
		Now:            t2,
	})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if !p3.CompletedAt.Equal(t1) {
		t.Errorf("duplicate completion overwrote CompletedAt: got %v, want %v", p3.CompletedAt, t1)
	}
}

func TestMergeProgress_ValidationErrors(t *testing.T) {
	if _, err := MergeProgress(nil, UpsertInput{UserID: "u1", AppID: "bad_app", TourID: "shop.intro", TourVersion: 1, Status: StatusSkipped}); !errors.Is(err, ErrInvalidAppID) {
		t.Errorf("expected ErrInvalidAppID, got %v", err)
	}
	if _, err := MergeProgress(nil, UpsertInput{UserID: "u1", AppID: "mobile", TourID: "INVALID", TourVersion: 1, Status: StatusSkipped}); !errors.Is(err, ErrInvalidTourID) {
		t.Errorf("expected ErrInvalidTourID, got %v", err)
	}
	if _, err := MergeProgress(nil, UpsertInput{UserID: "u1", AppID: "mobile", TourID: "shop.intro", TourVersion: 0, Status: StatusSkipped}); !errors.Is(err, ErrInvalidVersion) {
		t.Errorf("expected ErrInvalidVersion, got %v", err)
	}
	if _, err := MergeProgress(nil, UpsertInput{UserID: "u1", AppID: "mobile", TourID: "shop.intro", TourVersion: 1, Status: Status("DONE")}); !errors.Is(err, ErrInvalidStatus) {
		t.Errorf("expected ErrInvalidStatus, got %v", err)
	}
}

func TestMergeProgress_FinishedTourIsNeverReopened(t *testing.T) {
	for _, finished := range []Status{StatusCompleted, StatusSkipped} {
		in := UpsertInput{UserID: "u1", AppID: "shop_web", TourID: "shop.introduction", TourVersion: 1, Status: finished}
		done, err := MergeProgress(nil, in)
		if err != nil {
			t.Fatal(err)
		}
		in.Status = StatusInProgress
		replayed, err := MergeProgress(&done, in)
		if err != nil {
			t.Fatal(err)
		}
		if replayed.Status != finished {
			t.Errorf("replaying a %s tour reopened it as %s", finished, replayed.Status)
		}
	}
}
