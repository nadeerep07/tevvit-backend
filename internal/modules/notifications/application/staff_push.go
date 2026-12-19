package application

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"sync"
	"time"

	"github.com/tevvit/tevvit-backend/internal/platform/integrations/webpush"
)

// ErrPushUnavailable means this server has no web push key.
var ErrPushUnavailable = errors.New("phone alerts are not set up")

// PushStore remembers which devices staff turned alerts on for.
type PushStore interface {
	// SavePushSubscription links the device to this user and shop, moving it from anyone before.
	SavePushSubscription(ctx context.Context, organizationID, userID string, sub webpush.Subscription) error
	// DeletePushSubscription removes a device. With userID it must belong to that user.
	DeletePushSubscription(ctx context.Context, userID, endpoint string) error
	// DeleteUserPushSubscriptions removes all devices of a user.
	DeleteUserPushSubscriptions(ctx context.Context, userID string) error
	// ListPushSubscriptions returns the devices of a shop's active staff.
	ListPushSubscriptions(ctx context.Context, organizationID string) ([]webpush.Subscription, error)
}

// PushSender delivers one encrypted alert.
type PushSender interface {
	PublicKey() string
	Send(ctx context.Context, sub webpush.Subscription, payload []byte) error
}

// PushMessage is what the phone shows. Keep customer names and numbers out: screens may be locked.
type PushMessage struct {
	Title string `json:"title"`
	Body  string `json:"body"`
	// Tag makes a newer alert about the same thing replace the older one.
	Tag string `json:"tag"`
	// OrderID opens that order when the alert is tapped.
	OrderID string `json:"order_id,omitempty"`
}

// StaffPush sends alerts to staff phones and computers.
type StaffPush struct {
	Store  PushStore
	Sender PushSender
	Logger *slog.Logger
	slots  chan struct{}
}

// NewStaffPush returns nil when there is no sender, which turns the feature off.
func NewStaffPush(store PushStore, sender PushSender, logger *slog.Logger) *StaffPush {
	if store == nil || sender == nil {
		return nil
	}
	if logger == nil {
		logger = slog.Default()
	}
	return &StaffPush{Store: store, Sender: sender, Logger: logger, slots: make(chan struct{}, 8)}
}

// PublicKey is empty when alerts are not set up.
func (p *StaffPush) PublicKey() string {
	if p == nil {
		return ""
	}
	return p.Sender.PublicKey()
}

// Subscribe remembers a device; with test it also sends a first alert, so staff see that it works.
func (p *StaffPush) Subscribe(ctx context.Context, organizationID, userID string, sub webpush.Subscription, test bool) error {
	if p == nil {
		return ErrPushUnavailable
	}
	if err := sub.Validate(); err != nil {
		return err
	}
	if err := p.Store.SavePushSubscription(ctx, organizationID, userID, sub); err != nil {
		return err
	}
	if test {
		go p.deliver(context.WithoutCancel(ctx), []webpush.Subscription{sub}, PushMessage{
			Title: "Alerts are on", Body: "You will be told here when a customer answers a price or asks to cancel.", Tag: "test",
		})
	}
	return nil
}

// Unsubscribe forgets one of the user's devices, or all of them.
func (p *StaffPush) Unsubscribe(ctx context.Context, userID, endpoint string, allDevices bool) error {
	if p == nil {
		return nil
	}
	if allDevices {
		return p.Store.DeleteUserPushSubscriptions(ctx, userID)
	}
	return p.Store.DeletePushSubscription(ctx, userID, endpoint)
}

// NotifyShop alerts every device of the shop's active staff, in the background.
func (p *StaffPush) NotifyShop(ctx context.Context, organizationID string, msg PushMessage) {
	if p == nil {
		return
	}
	ctx = context.WithoutCancel(ctx)
	go func() {
		subs, err := p.Store.ListPushSubscriptions(ctx, organizationID)
		if err != nil {
			p.Logger.Error("list staff devices for alert", "error", err)
			return
		}
		p.deliver(ctx, subs, msg)
	}()
}

func (p *StaffPush) deliver(ctx context.Context, subs []webpush.Subscription, msg PushMessage) {
	payload, err := json.Marshal(msg)
	if err != nil {
		return
	}
	ctx, cancel := context.WithTimeout(ctx, time.Minute)
	defer cancel()
	var wg sync.WaitGroup
	for _, sub := range subs {
		p.slots <- struct{}{}
		wg.Go(func() {
			defer func() { <-p.slots }()
			err := p.Sender.Send(ctx, sub, payload)
			if errors.Is(err, webpush.ErrGone) {
				err = p.Store.DeletePushSubscription(ctx, "", sub.Endpoint)
			}
			if err != nil {
				p.Logger.Warn("staff alert not delivered", "error", err)
			}
		})
	}
	wg.Wait()
}
