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
		Timeout: 2 * time.Minute,
		// The sites are fixed, and none of them should send us elsewhere.
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	})
}

func catalogs(c *http.Client) []backup.Catalog {
	web := &web{c}
	return []backup.Catalog{
		&playStation{web},
		&list{web: web, platform: "ps3", id: serial(""), names: ps3Names, picture: "aldostools/Resources/main/COV/%s.JPG"},
		&list{web: web, platform: "vita", id: serial(""), names: vitaNames, picture: "andiweli/hexflow-covers/main/Covers/PSVita/%s.png"},
		&list{web: web, platform: "psp", id: serial(""), names: pspNames, picture: "andiweli/hexflow-covers/main/Covers/PSP/%s.png"},
		&list{web: web, platform: "ps2", id: serial("-"), names: ps2Names, picture: "xlenore/ps2-covers/main/covers/default/%s.jpg"},
		&list{web: web, platform: "ps1", id: serial("-"), names: ps1Names, picture: "xlenore/psx-covers/main/covers/default/%s.jpg"},
		&list{web: web, platform: "xbox360", id: titleID, names: xbox360Names, picture: "xenia-manager/x360db/main/titles/%s/artwork/boxart.jpg"},
	}
}

type web struct{ http *http.Client }

// get reads a file, up to max bytes.
func (w *web) get(ctx context.Context, url string, max int64) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", "secure-save")
	res, err := w.http.Do(req)
	if err != nil {
		return nil, err
	}
	defer res.Body.Close()
	switch res.StatusCode {
	case http.StatusOK:
	case http.StatusNotFound:
		return nil, errMissing
	default:
		return nil, fmt.Errorf("%s: %s", url, res.Status)
	}
	b, err := io.ReadAll(io.LimitReader(res.Body, max+1))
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

// list is a catalog for one platform: files with names on GitHub, and a picture per game.
type list struct {
	*web
	platform string
	id       func(game string) string // the id as the lists spell it, or "" if it is not one
	names    func(ctx context.Context, w *web, add func(id, name string)) error
	picture  string // the address of a cover, with %s for the id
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
		out[g] = backup.Details{Cover: l.cover(github + fmt.Sprintf(l.picture, id))}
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
