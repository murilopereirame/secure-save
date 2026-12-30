package backup

import (
	"context"
	"errors"
	"log/slog"
	"os"
	"path/filepath"
	"slices"
	"time"

	"github.com/murilopereirame/secure-save/internal/store"
)

const (
	lookupAgain = 7 * 24 * time.Hour // for games that are not in a catalog, as the lists are long and change slowly
	lookupRetry = time.Hour          // when a catalog could not be reached
)

// Catalog is a public list on the internet that knows games by their id.
//
// It is only asked when the person turned that on, and only about games whose console sent no name
// or cover. A new one goes in internal/lookup and is added to New there.
type Catalog interface {
	Platforms() []string
	// Find returns what it knows about games, by the same ids. Those it does not know are left out.
	Find(ctx context.Context, games []string) (map[string]Details, error)
}

// Details is what a catalog knows about a game. Either can be missing.
type Details struct {
	Name string
	// Cover fetches the picture. It returns nil when there is none.
	Cover func(ctx context.Context) ([]byte, error)
}

// LookupPlatforms lists the platforms that can be looked up online.
func (s *Service) LookupPlatforms() []string {
	var out []string
	for _, p := range knownPlatforms {
		if slices.ContainsFunc(s.Catalogs, func(c Catalog) bool { return slices.Contains(c.Platforms(), p.ID) }) {
			out = append(out, p.Name)
		}
	}
	return out
}

// SetLookup turns looking up names and covers online on or off. What was found stays.
func (s *Service) SetLookup(on bool) error {
	err := s.Store.Update(func(st *store.State) error { st.Lookup = on; return nil })
	poke(s.named)
	return err
}

// foundCoverPath is where a picture from a catalog goes. The console's own wins over it.
func (s *Service) foundCoverPath(platform, game string) string {
	return filepath.Join(s.DataDir, "covers", "online", platform+"_"+game)
}

// lookUp fills in the names and covers that no console sent. next holds when to ask about a game again.
func (s *Service) lookUp(ctx context.Context, next map[string]time.Time) {
	if !s.Store.Get().Lookup {
		clear(next)
		return
	}
	games, err := s.Games()
	if err != nil {
		return
	}
	for _, c := range s.Catalogs {
		missing := map[string]Game{}
		var ids []string
		for _, g := range games {
			key := Save{Platform: g.Platform, Game: g.ID}.GameKey()
			if (g.named && g.Cover) || !slices.Contains(c.Platforms(), g.Platform) || time.Now().Before(next[key]) {
				continue
			}
			missing[key] = g
			if !slices.Contains(ids, g.ID) {
				ids = append(ids, g.ID)
			}
		}
		if len(ids) == 0 {
			continue
		}
		found, err := c.Find(ctx, ids)
		if err != nil {
			slog.Warn("could not look up games online", "error", err)
		}
		names := map[string]string{}
		for key, g := range missing {
			if name := cleanName(found[g.ID].Name); name != "" {
				names[key] = name
			}
		}
		// Names first: they are all here, while covers are fetched one by one.
		if err := s.fillNames(names); err != nil {
			slog.Error("could not save the names of games", "error", err)
		}
		for key, g := range missing {
			next[key] = time.Now().Add(lookupAgain)
			if err != nil {
				next[key] = time.Now().Add(lookupRetry)
			}
			d := found[g.ID]
			if g.Cover || d.Cover == nil {
				continue
			}
			if err := s.keepFound(ctx, g, d); err != nil {
				slog.Warn("could not fetch a cover", "game", key, "error", err)
				next[key] = time.Now().Add(lookupRetry)
			}
		}
	}
}

func (s *Service) keepFound(ctx context.Context, g Game, d Details) error {
	picture, err := d.Cover(ctx)
	if err != nil || picture == nil {
		return err
	}
	if !isPicture(picture) {
		return errors.New("not a picture")
	}
	return os.WriteFile(s.foundCoverPath(g.Platform, g.ID), picture, 0o600)
}

// fillNames names the games that have no name yet.
func (s *Service) fillNames(names map[string]string) error {
	if len(names) == 0 {
		return nil
	}
	return s.Store.Update(func(st *store.State) error {
		if st.Games == nil {
			st.Games = map[string]string{}
		}
		for key, name := range names {
			if st.Games[key] == "" {
				st.Games[key] = name
			}
		}
		return nil
	})
}
