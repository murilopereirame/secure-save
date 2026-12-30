// Package store keeps the app's own state in one file. Secrets in it are encrypted with a key
// derived from APP_SECRET, so the file alone gives nothing away.
package store

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/hkdf"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sync"
	"time"
)

// Remote is where the backups are: a folder on a storage provider configured in rclone.
type Remote struct {
	Name     string `json:"name"`
	Type     string `json:"type"`
	Provider string `json:"provider"`
	Path     string `json:"path"`
}

// Fs is the remote as rclone spells it.
func (r Remote) Fs() string { return r.Name + ":" + r.Path }

// Run is one finished backup run.
type Run struct {
	Started  time.Time `json:"started"`
	Seconds  int       `json:"seconds"`
	Saves    int       `json:"saves"`
	Uploaded int64     `json:"uploaded"`
	Error    string    `json:"error,omitempty"`
}

// Session is a signed-in browser. Only the hash of its token is kept.
type Session struct {
	Hash    string    `json:"hash"`
	Expires time.Time `json:"expires"`
}

// Device is a console or program that may send and fetch saves of one platform with its own key.
type Device struct {
	ID       string    `json:"id"`
	Name     string    `json:"name"`
	Platform string    `json:"platform"`
	Hash     string    `json:"hash"`
	Created  time.Time `json:"created"`
	LastSeen time.Time `json:"last_seen,omitzero"`
}

// State is everything the app remembers.
type State struct {
	Username      string                       `json:"username,omitempty"`
	PasswordHash  string                       `json:"password_hash,omitempty"`
	Sessions      []Session                    `json:"sessions,omitempty"`
	Remote        *Remote                      `json:"remote,omitempty"`
	ResticKey     string                       `json:"restic_key,omitempty"`     // sealed
	ServePassword string                       `json:"serve_password,omitempty"` // sealed
	Devices       []Device                     `json:"devices,omitempty"`
	Sources       map[string]map[string]string `json:"sources,omitempty"`   // source id to its settings
	Games         map[string]string            `json:"games,omitempty"`     // "platform/game" to its name
	Profiles      map[string]string            `json:"profiles,omitempty"`  // "platform/profile" to its name
	Platforms     map[string]string            `json:"platforms,omitempty"` // platform id to its name, as typed
	Lookup        bool                         `json:"lookup,omitempty"`    // look up missing names and covers online
	Runs          []Run                        `json:"runs,omitempty"`
}

// Store is the state file. It is safe for concurrent use.
type Store struct {
	mu   sync.Mutex
	path string
	aead cipher.AEAD
	st   State
}

// Open reads the state in dir, or starts an empty one.
func Open(dir, secret string) (*Store, error) {
	if len(secret) < 32 {
		return nil, errors.New("APP_SECRET must be at least 32 characters")
	}
	key, err := hkdf.Key(sha256.New, []byte(secret), nil, "secure-save state v1", 32)
	if err != nil {
		return nil, err
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, err
	}
	aead, err := cipher.NewGCM(block)
	if err != nil {
		return nil, err
	}
	s := &Store{path: filepath.Join(dir, "state.json"), aead: aead}
	b, err := os.ReadFile(s.path)
	if errors.Is(err, fs.ErrNotExist) {
		return s, nil
	}
	if err != nil {
		return nil, err
	}
	if err := json.Unmarshal(b, &s.st); err != nil {
		return nil, fmt.Errorf("%s is damaged: %w", s.path, err)
	}
	if s.st.ResticKey != "" {
		if _, err := s.Unseal(s.st.ResticKey); err != nil {
			return nil, errors.New("APP_SECRET is not the one this data was saved with")
		}
	}
	return s, nil
}

// Get returns a copy of the state.
func (s *Store) Get() State {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.st.clone()
}

func (st State) clone() State {
	b, _ := json.Marshal(st)
	var c State
	_ = json.Unmarshal(b, &c)
	return c
}

// Update changes the state and writes it. When the write or fn fails, nothing changes.
func (s *Store) Update(fn func(*State) error) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	next := s.st.clone()
	if err := fn(&next); err != nil {
		return err
	}
	b, err := json.MarshalIndent(next, "", "  ")
	if err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(s.path), ".state-*")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	_, err = tmp.Write(b)
	if err == nil {
		err = tmp.Sync()
	}
	if cerr := tmp.Close(); err == nil {
		err = cerr
	}
	if err == nil {
		err = os.Rename(tmp.Name(), s.path)
	}
	if err != nil {
		return err
	}
	s.st = next
	return nil
}

// Seal encrypts a secret for the state file.
func (s *Store) Seal(plain string) string {
	nonce := make([]byte, s.aead.NonceSize())
	rand.Read(nonce)
	return base64.StdEncoding.EncodeToString(s.aead.Seal(nonce, nonce, []byte(plain), nil))
}

// Unseal decrypts what Seal made.
func (s *Store) Unseal(sealed string) (string, error) {
	b, err := base64.StdEncoding.DecodeString(sealed)
	if err != nil || len(b) < s.aead.NonceSize() {
		return "", errors.New("damaged secret")
	}
	p, err := s.aead.Open(nil, b[:s.aead.NonceSize()], b[s.aead.NonceSize():], nil)
	if err != nil {
		return "", errors.New("wrong key for secret")
	}
	return string(p), nil
}

// Source returns a source's own settings. Don't change the map.
func (s *Store) Source(id string) map[string]string { return s.Get().Sources[id] }

// SetSource replaces a source's settings.
func (s *Store) SetSource(id string, settings map[string]string) error {
	return s.Update(func(st *State) error {
		if st.Sources == nil {
			st.Sources = map[string]map[string]string{}
		}
		st.Sources[id] = settings
		return nil
	})
}
