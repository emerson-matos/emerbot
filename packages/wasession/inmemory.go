package wasession

import (
	"context"
	"sync"
	"time"
)

// InMemoryStore implements Store for tests and local development.
type InMemoryStore struct {
	mu        sync.RWMutex
	expires   map[string]time.Time // key: phone -> session expiry
	processed map[string]time.Time // key: message ID -> dedup expiry
	links     map[string]string    // key: business-scoped user ID -> phone
}

func NewInMemoryStore() *InMemoryStore {
	return &InMemoryStore{
		expires:   make(map[string]time.Time),
		processed: make(map[string]time.Time),
		links:     make(map[string]string),
	}
}

func (s *InMemoryStore) RecordInbound(_ context.Context, phone string, at time.Time) error {
	exp := at.Add(Window)
	s.mu.Lock()
	defer s.mu.Unlock()
	// Only ever extend the window — a delayed retry of an older message must
	// not shorten it.
	if cur, ok := s.expires[phone]; !ok || exp.After(cur) {
		s.expires[phone] = exp
	}
	return nil
}

func (s *InMemoryStore) LinkUserID(_ context.Context, userID, phone string) error {
	if userID == "" || phone == "" {
		return nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.links[userID] = phone
	return nil
}

func (s *InMemoryStore) PhoneForUserID(_ context.Context, userID string) (string, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.links[userID], nil
}

func (s *InMemoryStore) Processed(_ context.Context, messageID string, now time.Time) (bool, error) {
	if messageID == "" {
		return false, nil
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	exp, ok := s.processed[messageID]
	return ok && exp.After(now), nil
}

func (s *InMemoryStore) MarkProcessed(_ context.Context, messageID string, now time.Time) (bool, error) {
	if messageID == "" {
		return true, nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if exp, ok := s.processed[messageID]; ok && exp.After(now) {
		return false, nil
	}
	s.processed[messageID] = now.Add(DedupWindow)
	return true, nil
}

func (s *InMemoryStore) ActiveUntil(_ context.Context, phone string) (time.Time, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.expires[phone], nil
}

func (s *InMemoryStore) Active(ctx context.Context, phone string, now time.Time) (bool, error) {
	exp, err := s.ActiveUntil(ctx, phone)
	if err != nil {
		return false, err
	}
	return !exp.IsZero() && exp.After(now), nil
}
