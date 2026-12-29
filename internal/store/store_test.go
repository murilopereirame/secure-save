package store

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestSecretsAndReopening(t *testing.T) {
	dir, key := t.TempDir(), strings.Repeat("k", 32)
	s, err := Open(dir, key)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.Update(func(st *State) error { st.ResticKey = s.Seal("the password"); return nil }); err != nil {
		t.Fatal(err)
	}
	if err := s.Update(func(st *State) error { st.Username = "x"; return errors.New("no") }); err == nil || s.Get().Username != "" {
		t.Fatal("a failed change was kept")
	}
	b, _ := os.ReadFile(filepath.Join(dir, "state.json"))
	if strings.Contains(string(b), "the password") {
		t.Fatal("the password is readable on disk")
	}
	s, err = Open(dir, key)
	if err != nil {
		t.Fatal(err)
	}
	if p, err := s.Unseal(s.Get().ResticKey); err != nil || p != "the password" {
		t.Fatalf("got %q, %v", p, err)
	}
	if _, err := Open(dir, strings.Repeat("x", 32)); err == nil {
		t.Fatal("another APP_SECRET opened the data")
	}
	if _, err := Open(t.TempDir(), "short"); err == nil {
		t.Fatal("a short APP_SECRET was accepted")
	}
}
