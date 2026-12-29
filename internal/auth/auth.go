// Package auth signs the one user in: Argon2id passwords, random session tokens and a slow-down
// for wrong guesses.
package auth

import (
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"

	"golang.org/x/crypto/argon2"

	"github.com/murilopereirame/secure-save/internal/store"
)

const (
	sessionLife = 7 * 24 * time.Hour
	maxSessions = 20
	minPassword = 10
	maxPassword = 256

	argonTime    = 3
	argonMemory  = 64 * 1024
	argonThreads = 2
)

var (
	ErrWrong     = errors.New("wrong username or password")
	ErrCode      = errors.New("wrong setup code")
	ErrDone      = errors.New("the account already exists")
	ErrThrottled = errors.New("too many wrong attempts, try again in a few minutes")
)

// Auth checks who may use the app.
type Auth struct {
	store *store.Store
	code  string
	dummy string

	hashing sync.Mutex // one hash at a time: each takes 64 MiB
	mu      sync.Mutex
	fails   map[string]failure
	now     func() time.Time
}

type failure struct {
	count int
	until time.Time
}

// New makes an Auth. SetupCode is what the first person must know to create the account.
func New(s *store.Store) *Auth {
	return &Auth{store: s, code: Token(6), dummy: hashPassword(Token(16)), fails: map[string]failure{}, now: time.Now}
}

// Token is n random bytes in hex.
func Token(n int) string {
	b := make([]byte, n)
	rand.Read(b)
	return hex.EncodeToString(b)
}

// SetupCode is printed in the log until the account exists.
func (a *Auth) SetupCode() string { return a.code }

// NeedsSetup reports whether there is no account yet.
func (a *Auth) NeedsSetup() bool { return a.store.Get().PasswordHash == "" }

// Setup creates the account.
func (a *Auth) Setup(client, code, username, password string) error {
	if !a.NeedsSetup() {
		return ErrDone
	}
	if err := a.allowed(client); err != nil {
		return err
	}
	if subtle.ConstantTimeCompare([]byte(strings.TrimSpace(code)), []byte(a.code)) != 1 {
		a.failed(client)
		return ErrCode
	}
	username = strings.TrimSpace(username)
	if username == "" || len(username) > 64 {
		return errors.New("choose a username of 1 to 64 characters")
	}
	if len(password) < minPassword || len(password) > maxPassword {
		return fmt.Errorf("choose a password of at least %d characters", minPassword)
	}
	a.hashing.Lock()
	hash := hashPassword(password)
	a.hashing.Unlock()
	return a.store.Update(func(s *store.State) error {
		if s.PasswordHash != "" {
			return ErrDone
		}
		s.Username, s.PasswordHash = username, hash
		return nil
	})
}

// Check tests the username and password, counting wrong ones against client.
func (a *Auth) Check(client, username, password string) error {
	if err := a.allowed(client); err != nil {
		return err
	}
	st := a.store.Get()
	hash := st.PasswordHash
	if hash == "" {
		hash = a.dummy
	}
	a.hashing.Lock()
	ok := len(password) <= maxPassword && verifyPassword(hash, password)
	a.hashing.Unlock()
	same := subtle.ConstantTimeCompare([]byte(username), []byte(st.Username)) == 1
	if !ok || !same || st.PasswordHash == "" {
		a.failed(client)
		return ErrWrong
	}
	a.mu.Lock()
	delete(a.fails, client)
	a.mu.Unlock()
	return nil
}

// Login checks the password and starts a session.
func (a *Auth) Login(client, username, password string) (token string, expires time.Time, err error) {
	if err := a.Check(client, username, password); err != nil {
		return "", time.Time{}, err
	}
	token, expires = Token(32), a.now().Add(sessionLife)
	err = a.store.Update(func(s *store.State) error {
		keep := []store.Session{{Hash: hashToken(token), Expires: expires}}
		for _, x := range s.Sessions {
			if x.Expires.After(a.now()) && len(keep) < maxSessions {
				keep = append(keep, x)
			}
		}
		s.Sessions = keep
		return nil
	})
	return token, expires, err
}

// Valid reports whether token is a live session.
func (a *Auth) Valid(token string) bool {
	if token == "" {
		return false
	}
	h := []byte(hashToken(token))
	ok := false
	for _, s := range a.store.Get().Sessions {
		if subtle.ConstantTimeCompare(h, []byte(s.Hash)) == 1 && s.Expires.After(a.now()) {
			ok = true
		}
	}
	return ok
}

// Logout ends the session.
func (a *Auth) Logout(token string) error {
	h := hashToken(token)
	return a.store.Update(func(s *store.State) error {
		var keep []store.Session
		for _, x := range s.Sessions {
			if x.Hash != h {
				keep = append(keep, x)
			}
		}
		s.Sessions = keep
		return nil
	})
}

func (a *Auth) allowed(client string) error {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.fails[client].until.After(a.now()) {
		return ErrThrottled
	}
	return nil
}

// failed lets five wrong attempts through, then doubles the wait from 30 seconds up to an hour.
func (a *Auth) failed(client string) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if len(a.fails) > 10000 {
		for k, f := range a.fails {
			if f.until.Before(a.now()) {
				delete(a.fails, k)
			}
		}
	}
	f := a.fails[client]
	f.count++
	if f.count >= 5 {
		f.until = a.now().Add(min(30*time.Second<<min(f.count-5, 7), time.Hour))
	}
	a.fails[client] = f
}

func hashToken(t string) string {
	h := sha256.Sum256([]byte(t))
	return hex.EncodeToString(h[:])
}

func hashPassword(p string) string {
	salt := make([]byte, 16)
	rand.Read(salt)
	k := argon2.IDKey([]byte(p), salt, argonTime, argonMemory, argonThreads, 32)
	e := base64.RawStdEncoding.EncodeToString
	return fmt.Sprintf("$argon2id$v=%d$m=%d,t=%d,p=%d$%s$%s", argon2.Version, argonMemory, argonTime, argonThreads, e(salt), e(k))
}

func verifyPassword(hash, p string) bool {
	parts := strings.Split(hash, "$")
	if len(parts) != 6 || parts[1] != "argon2id" {
		return false
	}
	var m, t uint32
	var par uint8
	if _, err := fmt.Sscanf(parts[3], "m=%d,t=%d,p=%d", &m, &t, &par); err != nil {
		return false
	}
	salt, err1 := base64.RawStdEncoding.DecodeString(parts[4])
	want, err2 := base64.RawStdEncoding.DecodeString(parts[5])
	if err1 != nil || err2 != nil || len(want) == 0 {
		return false
	}
	return subtle.ConstantTimeCompare(argon2.IDKey([]byte(p), salt, t, m, par, uint32(len(want))), want) == 1
}
