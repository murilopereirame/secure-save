package lookup

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"regexp"
	"strings"

	"github.com/murilopereirame/secure-save/internal/backup"
)

const (
	titlesURL = github + "andshrew/PlayStation-Titles/main/All_Titles.tsv"
	storeURL  = github + "Ephellon/game-store-catalog/main/psn/!.json"
	images    = "https://image.api.playstation.com/"
)

var storeID = regexp.MustCompile(`(?:CUSA|PPSA)\d{5}`)

// playStation knows PS4 and PS5 games. A PS5 has saves of both.
//
// One list has every title id with its name and concept, which is the game across regions and
// consoles. The other has the pictures, but only of the American store. The concept joins them.
type playStation struct{ *web }

func (*playStation) Platforms() []string { return []string{"ps4", "ps5"} }

func (p *playStation) Find(ctx context.Context, games []string) (map[string]backup.Details, error) {
	id := serial("")
	wanted := map[string]string{} // id to its concept
	for _, g := range games {
		if t := id(g); t != "" {
			wanted[t] = ""
		}
	}
	if len(wanted) == 0 {
		return nil, nil
	}
	titles, err := p.get(ctx, titlesURL, maxList)
	if err != nil {
		return nil, err
	}
	names, concepts := map[string]string{}, map[string]bool{}
	each := func(fn func(title, concept, name string)) error {
		s := lines(titles)
		for s.Scan() {
			if f := strings.Split(s.Text(), "\t"); len(f) >= 3 {
				title, _, _ := strings.Cut(f[0], "_")
				fn(title, f[1], f[2])
			}
		}
		return s.Err()
	}
	err = each(func(title, concept, name string) {
		if _, ok := wanted[title]; ok && names[title] == "" {
			names[title] = name
			if concept != "" && concept != "0" {
				wanted[title], concepts[concept] = concept, true
			}
		}
	})
	if err != nil {
		return nil, err
	}
	same := map[string][]string{} // concept to its ids
	err = each(func(title, concept, _ string) {
		if concepts[concept] {
			same[concept] = append(same[concept], title)
		}
	})
	pictures, perr := p.pictures(ctx)

	out := map[string]backup.Details{}
	for _, g := range games {
		t := id(g)
		if t == "" {
			continue
		}
		d := backup.Details{Name: names[t]}
		if at := picture(t, same[wanted[t]], pictures); at != "" {
			d.Cover = p.cover(at + "?w=440")
		}
		out[g] = d
	}
	return out, errors.Join(err, perr)
}

// picture picks the title's own picture, or else that of the same game elsewhere, on the same console first.
func picture(title string, same []string, pictures map[string]string) string {
	if at := pictures[title]; at != "" {
		return at
	}
	var other string
	for _, t := range same {
		at := pictures[t]
		if at != "" && t[:4] == title[:4] {
			return at
		}
		if other == "" {
			other = at
		}
	}
	return other
}

// pictures reads the store's list: a ["name", {…}] pair on each line.
func (p *playStation) pictures(ctx context.Context) (map[string]string, error) {
	// Its author plans to rename the files to .jsonl.
	b, err := p.get(ctx, storeURL, maxList)
	if errors.Is(err, errMissing) {
		b, err = p.get(ctx, storeURL+"l", maxList)
	}
	if err != nil {
		return nil, err
	}
	out := map[string]string{}
	s := lines(b)
	for s.Scan() {
		var pair []json.RawMessage
		var game struct{ Image, UUID string }
		if json.Unmarshal(bytes.TrimSuffix(bytes.TrimSpace(s.Bytes()), []byte(",")), &pair) != nil || len(pair) != 2 ||
			json.Unmarshal(pair[1], &game) != nil {
			continue
		}
		at, _, _ := strings.Cut(game.Image, "?")
		if id := storeID.FindString(game.UUID); id != "" && strings.HasPrefix(at, images) {
			out[id] = at
		}
	}
	if len(out) == 0 {
		return nil, errors.New("the list of PlayStation pictures can't be read")
	}
	return out, s.Err()
}
