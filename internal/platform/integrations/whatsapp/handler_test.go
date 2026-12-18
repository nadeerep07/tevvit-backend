package whatsapp

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

const (
	testSecret = "app-secret"
	testPhone  = "1234567890"
)

type fakeDeliveries struct {
	got     []DeliveryUpdate
	matched bool
	err     error
}

func (f *fakeDeliveries) RecordDelivery(_ context.Context, u DeliveryUpdate) (bool, error) {
	f.got = append(f.got, u)
	return f.matched, f.err
}

type fakeReplies struct {
	got []QuotationReply
	err error
}

func (f *fakeReplies) HandleQuotationReply(_ context.Context, r QuotationReply) error {
	f.got = append(f.got, r)
	return f.err
}

func newTestHandler(d *fakeDeliveries, r *fakeReplies) WebhookHandler {
	return WebhookHandler{
		Config:     Config{AppSecret: testSecret, WebhookVerifyToken: "verify-me", PhoneNumberID: testPhone},
		Deliveries: d,
		Replies:    r,
		Now:        func() time.Time { return time.Unix(1_800_000_000, 0) },
	}
}

func post(h WebhookHandler, body, signature string) int {
	req := httptest.NewRequest(http.MethodPost, "/", strings.NewReader(body))
	req.Header.Set("X-Hub-Signature-256", signature)
	rec := httptest.NewRecorder()
	h.Receive(rec, req)
	return rec.Code
}

func statusBody(phoneID string, ts int64) string {
	return fmt.Sprintf(`{"entry":[{"changes":[{"field":"messages","value":{"metadata":{"phone_number_id":%q},"statuses":[{"id":"wamid.1","status":"delivered","timestamp":"%d"}]}}]}]}`, phoneID, ts)
}

func buttonBody(payload string) string {
	return fmt.Sprintf(`{"entry":[{"changes":[{"field":"messages","value":{"metadata":{"phone_number_id":%q},"messages":[{"id":"wamid.2","from":"971500000001","type":"button","button":{"payload":%q,"text":"Approve"}}]}}]}]}`, testPhone, payload)
}

func TestWebhookVerify(t *testing.T) {
	cases := []struct {
		name, configured, query string
		want                    int
	}{
		{"valid", "verify-me", "hub.mode=subscribe&hub.verify_token=verify-me&hub.challenge=42", 200},
		{"wrong token", "verify-me", "hub.mode=subscribe&hub.verify_token=nope&hub.challenge=42", 403},
		{"unconfigured", "", "hub.mode=subscribe&hub.verify_token=&hub.challenge=42", 503},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			h := WebhookHandler{Config: Config{WebhookVerifyToken: tc.configured}}
			rec := httptest.NewRecorder()
			h.Verify(rec, httptest.NewRequest(http.MethodGet, "/?"+tc.query, nil))
			if rec.Code != tc.want {
				t.Fatalf("status = %d, want %d", rec.Code, tc.want)
			}
			if tc.want == 200 && rec.Body.String() != "42" {
				t.Fatalf("challenge = %q", rec.Body.String())
			}
		})
	}
}

func TestWebhookReceiveRejectsUnauthenticatedBodies(t *testing.T) {
	body := statusBody(testPhone, 1)
	d, r := &fakeDeliveries{matched: true}, &fakeReplies{}
	h := newTestHandler(d, r)
	for _, sig := range []string{"", "sha256=00", ComputeSignature256([]byte(body), "other")} {
		if code := post(h, body, sig); code != 401 {
			t.Fatalf("signature %q: status = %d, want 401", sig, code)
		}
	}
	h.Config.AppSecret = ""
	if code := post(h, body, ComputeSignature256([]byte(body), "")); code != 503 {
		t.Fatalf("unconfigured status = %d, want 503", code)
	}
	if len(d.got) != 0 {
		t.Fatal("unauthenticated event was processed")
	}
	big := strings.Repeat("x", maxWebhookBodyBytes+1)
	if code := post(newTestHandler(d, r), big, ComputeSignature256([]byte(big), testSecret)); code != 413 {
		t.Fatalf("oversized status = %d, want 413", code)
	}
}

func TestWebhookReceiveDeliveryOutcomes(t *testing.T) {
	cases := []struct {
		name      string
		phoneID   string
		ts        int64
		matched   bool
		err       error
		want      int
		wantCalls int
	}{
		{"matched", testPhone, 1_799_999_999, true, nil, 200, 1},
		{"recent unmatched is redelivered", testPhone, 1_799_999_999, false, nil, 503, 1},
		{"old unmatched is acknowledged", testPhone, 1_700_000_000, false, nil, 200, 1},
		{"store failure is redelivered", testPhone, 1_700_000_000, false, errors.New("db down"), 503, 1},
		{"other number is ignored", "999", 1_799_999_999, false, nil, 200, 0},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			d := &fakeDeliveries{matched: tc.matched, err: tc.err}
			body := statusBody(tc.phoneID, tc.ts)
			if code := post(newTestHandler(d, &fakeReplies{}), body, ComputeSignature256([]byte(body), testSecret)); code != tc.want {
				t.Fatalf("status = %d, want %d", code, tc.want)
			}
			if len(d.got) != tc.wantCalls {
				t.Fatalf("calls = %d, want %d", len(d.got), tc.wantCalls)
			}
		})
	}
}

func TestWebhookReceiveReplyOutcomes(t *testing.T) {
	valid := "quote_approve:org:quote:v2"
	cases := []struct {
		name, payload string
		err           error
		want, calls   int
	}{
		{"accepted", valid, nil, 200, 1},
		{"rejected is acknowledged", valid, fmt.Errorf("%w: stale", ErrReplyRejected), 200, 1},
		{"transient is redelivered", valid, errors.New("db down"), 503, 1},
		{"free-form payload never decides", "yes please", nil, 200, 0},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			r := &fakeReplies{err: tc.err}
			body := buttonBody(tc.payload)
			if code := post(newTestHandler(&fakeDeliveries{}, r), body, ComputeSignature256([]byte(body), testSecret)); code != tc.want {
				t.Fatalf("status = %d, want %d", code, tc.want)
			}
			if len(r.got) != tc.calls {
				t.Fatalf("calls = %d, want %d", len(r.got), tc.calls)
			}
		})
	}
}
