// Package lookup finds names and covers of games by their id, in public lists on the internet.
//
// Names come from lists that are downloaded whole, so nobody learns which games are looked for.
// Covers are fetched one by one, and that does show the site which game it is.
package lookup

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/murilopereirame/secure-save/internal/backup"
)

const (
	github   = "https://raw.githubusercontent.com/"
	maxList  = 32 << 20
	maxCover = 4 << 20
)

var errMissing = errors.New("not there")

// New returns every catalog.
func New() []backup.Catalog {
	return catalogs(&http.Client{
		Timeout: 5 * time.Minute, // the longest list is 28 MB
		// The sites are fixed, and none of them should send us elsewhere.
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	})
}

func catalogs(c *http.Client) []backup.Catalog {
	web := &web{c}
	return []backup.Catalog{
		&playStation{web},
		&list{web: web, platform: "ps3", id: serial(""), names: ps3Names, picture: at("aldostools/Resources/main/COV/%s.JPG")},
		&list{web: web, platform: "vita", id: serial(""), names: vitaNames, picture: at("andiweli/hexflow-covers/main/Covers/PSVita/%s.png")},
		&list{web: web, platform: "psp", id: serial(""), names: pspNames, picture: at("andiweli/hexflow-covers/main/Covers/PSP/%s.png")},
		&list{web: web, platform: "ps2", id: serial("-"), names: ps2Names, picture: at("xlenore/ps2-covers/main/covers/default/%s.jpg")},
		&list{web: web, platform: "ps1", id: serial("-"), names: ps1Names, picture: at("xlenore/psx-covers/main/covers/default/%s.jpg")},
		&list{web: web, platform: "xbox360", id: titleID, names: xbox360Names, picture: at("xenia-manager/x360db/main/titles/%s/artwork/boxart.jpg")},
		&list{web: web, platform: "xbox", id: titleID, names: xboxNames, picture: xboxPicture},
		&nintendoSwitch{web},
		&steam{web},
		&retro{web: web, platform: "wii", system: "Nintendo - Wii", lists: "redump", codes: true},
		&retro{web: web, platform: "gamecube", system: "Nintendo - GameCube", lists: "redump", codes: true},
		&retro{web: web, platform: "n64", system: "Nintendo - Nintendo 64", lists: "no-intro", codes: true},
		&retro{web: web, platform: "game-boy-advance", system: "Nintendo - Game Boy Advance", lists: "no-intro", codes: true},
		&retro{web: web, platform: "snes", system: "Nintendo - Super Nintendo Entertainment System", lists: "no-intro"},
		&retro{web: web, platform: "nes", system: "Nintendo - Nintendo Entertainment System", lists: "no-intro"},
		&retro{web: web, platform: "game-boy", system: "Nintendo - Game Boy", lists: "no-intro"},
		&retro{web: web, platform: "game-boy-color", system: "Nintendo - Game Boy Color", lists: "no-intro"},
		&retro{web: web, platform: "mega-drive", system: "Sega - Mega Drive - Genesis", lists: "no-intro"},
	}
}

type web struct{ http *http.Client }

// open starts reading a file.
func (w *web) open(ctx context.Context, url string) (io.ReadCloser, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", "secure-save")
	res, err := w.http.Do(req)
	if err != nil {
		return nil, err
	}
	switch res.StatusCode {
	case http.StatusOK:
		return res.Body, nil
	case http.StatusNotFound, http.StatusNoContent:
		err = errMissing
	default:
		err = fmt.Errorf("%s: %s", url, res.Status)
	}
	res.Body.Close()
	return nil, err
}

// get reads a whole file, of up to max bytes.
func (w *web) get(ctx context.Context, url string, max int64) ([]byte, error) {
	body, err := w.open(ctx, url)
	if err != nil {
		return nil, err
	}
	defer body.Close()
	b, err := io.ReadAll(io.LimitReader(body, max+1))
	if err == nil && int64(len(b)) > max {
		err = fmt.Errorf("%s is too large", url)
	}
	return b, err
}

// cover is a picture at url, if there is one.
func (w *web) cover(url string) func(context.Context) ([]byte, error) {
	return func(ctx context.Context) ([]byte, error) {
		b, err := w.get(ctx, url, maxCover)
		if errors.Is(err, errMissing) {
			return nil, nil
		}
		return b, err
	}
}

// first is the first of these pictures that there is.
func (w *web) first(urls []string) func(context.Context) ([]byte, error) {
	return func(ctx context.Context) ([]byte, error) {
		var problems []error
		for _, u := range urls {
			b, err := w.cover(u)(ctx)
			if b != nil {
				return b, nil
			}
			problems = append(problems, err)
		}
		return nil, errors.Join(problems...)
	}
}

// list is a catalog for one platform: files with names on GitHub, and a picture per game.
type list struct {
	*web
	platform string
	id       func(game string) string // the id as the lists spell it, or "" if it is not one
	names    func(ctx context.Context, w *web, add func(id, name string)) error
	picture  func(id string) string // the address of its cover, or ""
}

// at is a picture on GitHub, with %s for the id.
func at(file string) func(string) string {
	return func(id string) string { return github + fmt.Sprintf(file, id) }
}

func (l *list) Platforms() []string { return []string{l.platform} }

func (l *list) Find(ctx context.Context, games []string) (map[string]backup.Details, error) {
	out, wanted := map[string]backup.Details{}, map[string][]string{}
	for _, g := range games {
		id := l.id(g)
		if id == "" {
			continue
		}
		wanted[id] = append(wanted[id], g)
		var d backup.Details
		if url := l.picture(id); url != "" {
			d.Cover = l.cover(url)
		}
		out[g] = d
	}
	if len(wanted) == 0 {
		return out, nil
	}
	err := l.names(ctx, l.web, func(id, name string) {
		for _, g := range wanted[l.id(id)] {
			if d := out[g]; d.Name == "" {
				d.Name = strings.TrimSpace(name)
				out[g] = d
			}
		}
	})
	return out, err // covers may still work without names
}
