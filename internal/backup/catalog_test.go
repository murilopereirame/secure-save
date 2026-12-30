package backup

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/murilopereirame/secure-save/internal/store"
)

// sleepy is a console that has one cover, and takes for ever to say it has no other.
type sleepy struct{ asked []string }

func (*sleepy) Info() Info                                       { return Info{ID: "sleepy", Platform: "ps5"} }
func (*sleepy) Offers(context.Context, bool) ([]Offer, error)    { return nil, nil }
func (*sleepy) Names(context.Context) (map[string]string, error) { return nil, nil }

func (s *sleepy) Cover(ctx context.Context, game string) ([]byte, error) {
	s.asked = append(s.asked, game)
	if game == "PPSA00003" {
		return []byte(png + "console"), nil
	}
	<-ctx.Done()
	return nil, ctx.Err()
}

type online struct{}

func (online) Platforms() []string { return []string{"ps5"} }

func (online) Find(_ context.Context, games []string) (map[string]Details, error) {
	out := map[string]Details{}
	for _, g := range games {
		out[g] = Details{Name: "Game " + g, Cover: func(context.Context) ([]byte, error) {
			if g == "PPSA00002" {
				return nil, errors.New("no answer")
			}
			return []byte(png + "online"), nil
		}}
	}
	return out, nil
}

const png = "\x89PNG\r\n\x1a\n"

// A console that is slow to say that it has no covers must not keep the lookup from running.
func TestLookupBehindSlowConsole(t *testing.T) {
	defer func(d time.Duration) { coversFor = d }(coversFor)
	coversFor = 50 * time.Millisecond
	st, err := store.Open(t.TempDir(), strings.Repeat("s", 32))
	if err != nil {
		t.Fatal(err)
	}
	console := &sleepy{}
	s, err := New(Config{Store: st, DataDir: t.TempDir(), Sources: []Source{console}, Catalogs: []Catalog{online{}}})
	if err != nil {
		t.Fatal(err)
	}
	for i := 1; i <= 3; i++ {
		save := Save{Platform: "ps5", Game: fmt.Sprintf("PPSA%05d", i), Profile: "me", File: "save.zip"}
		if _, err := s.Receive(save, strings.NewReader("a save")); err != nil {
			t.Fatal(err)
		}
	}
	if err := s.SetLookup(true); err != nil {
		t.Fatal(err)
	}
	asked := map[string]time.Time{}
	for range 4 {
		start := time.Now()
		_ = s.learn(t.Context(), "ps5", console, asked)
		if time.Since(start) > time.Second {
			t.Fatal("the console was waited for too long")
		}
	}
	if len(console.asked) != 3 {
		t.Errorf("every game is asked about once: %v", console.asked)
	}
	s.lookUp(t.Context(), map[string]time.Time{})
	games, err := s.Games()
	if err != nil || len(games) != 3 {
		t.Fatalf("%v %v", games, err)
	}
	for _, g := range games {
		if g.Name != "Game "+g.ID {
			t.Errorf("%s has no name although one was found: %q", g.ID, g.Name)
		}
		b, _, _ := s.Cover("ps5", g.ID)
		want := map[string]string{"PPSA00001": png + "online", "PPSA00002": "", "PPSA00003": png + "console"}[g.ID]
		if string(b) != want {
			t.Errorf("%s: cover %q, wanted %q", g.ID, b, want)
		}
	}
}
