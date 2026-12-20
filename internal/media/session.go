package media

import (
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"sync"
	"time"
)

// Session is a cast session's set of servable resources.
//
// Each session gets a 128-bit random token. Resources are addressed by an
// opaque ID. A request that names a token or resource ID that does not exist
// gets a 404, and a route stops working the moment its session is torn
// down.
type Session struct {
	// Token is the session token used in the URL path.
	Token string

	// CreatedAt is when the session started.
	CreatedAt time.Time

	mu        sync.RWMutex
	resources map[string]*Resource
}

// NewSession creates a session with a fresh 128-bit token.
func NewSession() (*Session, error) {
	token, err := randomToken(16)
	if err != nil {
		return nil, err
	}
	return &Session{
		Token:     token,
		CreatedAt: time.Now(),
		resources: make(map[string]*Resource),
	}, nil
}

// Register adds a source to the session and returns its opaque resource ID.
//
// The ID is random rather than derived from the path, so nothing about the
// file is recoverable from the URL.
func (s *Session) Register(src Source, extraHeaders map[string]string) (string, error) {
	id, err := randomToken(8)
	if err != nil {
		return "", err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.resources[id] = &Resource{ID: id, Source: src, ExtraHeaders: extraHeaders}
	return id, nil
}

// Lookup returns a resource by ID.
func (s *Session) Lookup(id string) (*Resource, bool) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	r, ok := s.resources[id]
	return r, ok
}

// Count returns the number of registered resources.
func (s *Session) Count() int {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return len(s.resources)
}

// resourceIDs returns the registered resource IDs.
//
// It is unexported because it is a test and diagnostic aid, not part of the
// public contract.
func (s *Session) resourceIDs() []string {
	s.mu.RLock()
	defer s.mu.RUnlock()
	out := make([]string, 0, len(s.resources))
	for id := range s.resources {
		out = append(out, id)
	}
	return out
}

// randomToken returns hex-encoded random bytes.
func randomToken(n int) (string, error) {
	b := make([]byte, n)
	if _, err := rand.Read(b); err != nil {
		return "", fmt.Errorf("generate token: %w", err)
	}
	return hex.EncodeToString(b), nil
}

// Registry holds the live sessions, keyed by token.
type Registry struct {
	mu       sync.RWMutex
	sessions map[string]*Session
}

// NewRegistry returns an empty registry.
func NewRegistry() *Registry {
	return &Registry{sessions: make(map[string]*Session)}
}

// Create makes a new session and registers it.
func (r *Registry) Create() (*Session, error) {
	s, err := NewSession()
	if err != nil {
		return nil, err
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	r.sessions[s.Token] = s
	return s, nil
}

// Get returns a session by token.
func (r *Registry) Get(token string) (*Session, bool) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	s, ok := r.sessions[token]
	return s, ok
}

// Remove tears down a session. Its routes stop working immediately.
func (r *Registry) Remove(token string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	delete(r.sessions, token)
}

// Count returns the number of live sessions.
func (r *Registry) Count() int {
	r.mu.RLock()
	defer r.mu.RUnlock()
	return len(r.sessions)
}
