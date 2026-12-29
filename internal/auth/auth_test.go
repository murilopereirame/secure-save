package auth

import (
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/murilopereirame/secure-save/internal/store"
)

func open(t *testing.T) *Auth {
	t.Helper()
	s, err := store.Open(t.TempDir(), strings.Repeat("k", 32))
	if err != nil {
		t.Fatal(err)
	}
	return New(s)
}

func TestAccountAndSessions(t *testing.T) {
	a := open(t)
	if err := a.Setup("c", "wrong", "me", "long enough password"); !errors.Is(err, ErrCode) {
		t.Fatalf("a wrong code gave %v", err)
	}
	if err := a.Setup("c", a.SetupCode(), "me", "short"); err == nil {
		t.Fatal("a short password was accepted")
	}
	if err := a.Setup("c", a.SetupCode(), "me", "long enough password"); err != nil {
		t.Fatal(err)
	}
	if err := a.Setup("c", a.SetupCode(), "you", "long enough password"); !errors.Is(err, ErrDone) {
		t.Fatalf("a second account gave %v", err)
	}
	if _, _, err := a.Login("c", "you", "long enough password"); !errors.Is(err, ErrWrong) {
		t.Fatalf("a wrong name gave %v", err)
	}
	token, _, err := a.Login("c", "me", "long enough password")
	if err != nil || !a.Valid(token) || a.Valid(token+"0") || a.Valid("") {
		t.Fatalf("sign-in went wrong: %v", err)
	}
	if strings.Contains(a.store.Get().Sessions[0].Hash, token) {
		t.Fatal("the session token was stored")
	}
	a.now = func() time.Time { return time.Now().Add(8 * 24 * time.Hour) }
	if a.Valid(token) {
		t.Fatal("an old session still works")
	}
	a.now = time.Now
	if err := a.Logout(token); err != nil || a.Valid(token) {
		t.Fatal("still signed in after signing out")
	}
}

func TestWrongGuessesAreSlowed(t *testing.T) {
	a := open(t)
	for range 5 {
		if err := a.Check("bad", "me", "guess"); !errors.Is(err, ErrWrong) {
			t.Fatal(err)
		}
	}
	if err := a.Check("bad", "me", "guess"); !errors.Is(err, ErrThrottled) {
		t.Fatalf("got %v", err)
	}
	if err := a.Check("other", "me", "guess"); !errors.Is(err, ErrWrong) {
		t.Fatalf("someone else was slowed too: %v", err)
	}
	a.now = func() time.Time { return time.Now().Add(31 * time.Second) }
	if err := a.Check("bad", "me", "guess"); !errors.Is(err, ErrWrong) {
		t.Fatalf("still slowed: %v", err)
	}
}
