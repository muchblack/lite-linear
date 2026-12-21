package auth

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"sync"
	"time"
)

type Sessions struct {
	mu      sync.Mutex
	entries map[[32]byte]time.Time
}

func NewSessions() *Sessions { return &Sessions{entries: make(map[[32]byte]time.Time)} }
func (s *Sessions) Create(now time.Time) (string, error) {
	var b [32]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "", err
	}
	token := base64.RawURLEncoding.EncodeToString(b[:])
	s.mu.Lock()
	defer s.mu.Unlock()
	for key, expiry := range s.entries {
		if !now.Before(expiry) {
			delete(s.entries, key)
		}
	}
	s.entries[sha256.Sum256([]byte(token))] = now.Add(24 * time.Hour)
	return token, nil
}
func (s *Sessions) Valid(token string, now time.Time) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	key := sha256.Sum256([]byte(token))
	expiry, ok := s.entries[key]
	if ok && !now.Before(expiry) {
		delete(s.entries, key)
		return false
	}
	return ok
}
func (s *Sessions) Delete(token string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.entries, sha256.Sum256([]byte(token)))
}
