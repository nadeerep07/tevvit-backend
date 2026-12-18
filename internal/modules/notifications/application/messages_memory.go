package application

import (
	"context"
	"fmt"
	"sort"
	"sync"
	"time"

	"github.com/tevvit/tevvit-backend/internal/modules/notifications/domain"
)

// InMemoryMessageStore is a MessageStore for tests and the database-free local mode.
type InMemoryMessageStore struct {
	mu       sync.Mutex
	settings map[string]map[string]MessageSetting
	messages map[string]map[string]*CustomerMessage // org -> id -> message
	keys     map[string]string                      // org|key -> id
	seq      int
}

// NewInMemoryMessageStore constructs an empty store.
func NewInMemoryMessageStore() *InMemoryMessageStore {
	return &InMemoryMessageStore{
		settings: map[string]map[string]MessageSetting{},
		messages: map[string]map[string]*CustomerMessage{},
		keys:     map[string]string{},
	}
}

func (m *InMemoryMessageStore) GetMessageSettings(_ context.Context, org string) (map[string]MessageSetting, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := map[string]MessageSetting{}
	for k, v := range m.settings[org] {
		out[k] = v
	}
	return out, nil
}

func (m *InMemoryMessageStore) SaveMessageSettings(_ context.Context, org string, in []MessageSetting, _ string, _ time.Time) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.settings[org] == nil {
		m.settings[org] = map[string]MessageSetting{}
	}
	for _, st := range in {
		m.settings[org][st.Event] = st
	}
	return nil
}

func (m *InMemoryMessageStore) CreateCustomerMessage(_ context.Context, org string, n NewCustomerMessage) (CustomerMessage, bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if id, ok := m.keys[org+"|"+n.IdempotencyKey]; ok {
		return *m.messages[org][id], false, nil
	}
	m.seq++
	id := fmt.Sprintf("00000000-0000-4000-8000-%012d", m.seq)
	msg := &CustomerMessage{
		ID: id, Event: n.Event, WorkOrderID: n.WorkOrderID, WorkOrderRef: n.WorkOrderRef,
		CustomerName: n.CustomerName, RecipientE164: n.RecipientE164, Text: n.Text,
		Status: n.Status, CreatedAt: n.CreatedAt, Params: map[string]string{},
	}
	for k, v := range n.Params {
		msg.Params[k] = v
	}
	if m.messages[org] == nil {
		m.messages[org] = map[string]*CustomerMessage{}
	}
	m.messages[org][id] = msg
	m.keys[org+"|"+n.IdempotencyKey] = id
	return *msg, true, nil
}

func (m *InMemoryMessageStore) ListCustomerMessages(_ context.Context, org string, f MessageFilter) ([]CustomerMessage, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := []CustomerMessage{}
	for _, msg := range m.messages[org] {
		if f.WorkOrderID != "" && msg.WorkOrderID != f.WorkOrderID {
			continue
		}
		if f.Status != "" && msg.Status != f.Status {
			continue
		}
		out = append(out, *msg)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID > out[j].ID })
	if f.Limit > 0 && len(out) > f.Limit {
		out = out[:f.Limit]
	}
	return out, nil
}

func (m *InMemoryMessageStore) GetCustomerMessage(_ context.Context, org, id string) (CustomerMessage, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	msg, ok := m.messages[org][id]
	if !ok {
		return CustomerMessage{}, domain.ErrMessageNotFound
	}
	return *msg, nil
}

func (m *InMemoryMessageStore) ResolveCustomerMessage(_ context.Context, org, id, status, text string, params map[string]string, _ string, now time.Time) (CustomerMessage, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	msg, ok := m.messages[org][id]
	if !ok {
		return CustomerMessage{}, domain.ErrMessageNotFound
	}
	if msg.Status != MessageAwaitingReview {
		return CustomerMessage{}, domain.ErrMessageNotAwaitingReview
	}
	msg.Status, msg.Text = status, text
	for k, v := range params {
		msg.Params[k] = v
	}
	if status != MessageAwaitingReview {
		t := now
		msg.ReviewedAt = &t
	}
	return *msg, nil
}
