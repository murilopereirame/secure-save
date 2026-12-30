package lookup

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strings"

	"github.com/murilopereirame/secure-save/internal/backup"
)

const (
	titlesURL = github + "andshrew/PlayStation-Titles/main/All_Titles.tsv"
	images    = "https://image.api.playstation.com/"
	// storeURL answers with a title's picture, also for many that are no longer sold. It wants a country.
	storeURL = "https://store.playstation.com/store/api/chihiro/00_09_000/titlecontainer/%s/999/%s_00/image?w=440&h=440"
)

var storeID = regexp.MustCompile(`(?:CUSA|PPSA)\d{5}`)

// playStation knows PS4 and PS5 games. A PS5 has saves of both.
//
// One list has every title id with its name and concept, which is the game across regions and
// consoles. The other has the pictures, but only of the American store. The concept joins them.
// What is in neither is asked of the store itself.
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
	names, products, concepts := map[string]string{}, map[string]string{}, map[string]bool{}
	each := func(fn func(title string, f []string)) error {
		s := lines(titles)
		for s.Scan() {
			// titleId, conceptId, name, contentId and more
			if f := strings.Split(s.Text(), "\t"); len(f) >= 4 {
				title, _, _ := strings.Cut(f[0], "_")
				fn(title, f)
			}
		}
		return s.Err()
	}
	err = each(func(title string, f []string) {
		if _, ok := wanted[title]; ok && names[title] == "" {
			names[title], products[title] = f[2], f[3]
			if f[1] != "" && f[1] != "0" {
				wanted[title], concepts[f[1]] = f[1], true
			}
		}
	})
	if err != nil {
		return nil, err
	}
	same := map[string][]string{} // concept to its ids
	err = each(func(title string, f []string) {
		if concepts[f[1]] {
			same[f[1]] = append(same[f[1]], title)
		}
	})
	pictures, perr := p.pictures(ctx)

	out := map[string]backup.Details{}
	for _, g := range games {
		t := id(g)
		if t == "" || (t[:4] != "CUSA" && t[:4] != "PPSA") {
			continue
		}
		var urls []string
		if at := picture(t, products[t], same[wanted[t]], pictures); at != "" {
			urls = append(urls, at+"?w=440")
		}
		for _, c := range countries(products[t]) {
			urls = append(urls, fmt.Sprintf(storeURL, c, t))
		}
		out[g] = backup.Details{Name: names[t], Cover: p.first(urls)}
	}
	return out, errors.Join(err, perr)
}

// countries lists the stores to ask, the one a product is from first. Its id starts with the region.
func countries(product string) []string {
	const american = "US/en"
	for region, c := range map[string]string{"E": "GB/en", "J": "JP/ja", "H": "HK/en", "K": "KR/ko"} {
		if strings.HasPrefix(product, region) {
			return []string{c, american}
		}
	}
	return []string{american}
}

// picture picks the title's own picture, or else that of the same game elsewhere, on the same console first.
func picture(title, product string, same []string, pictures map[string][]storeEntry) string {
	if own := pictures[title]; len(own) > 0 {
		// Bundles and special editions share the id. The plain game has the product id of the list, or the shortest name.
		if i := slices.IndexFunc(own, func(e storeEntry) bool { return e.UUID == product }); i >= 0 {
			return own[i].Image
		}
		return shortest(own)
	}
	var here, elsewhere []storeEntry
	for _, t := range same {
		if t[:4] == title[:4] {
			here = append(here, pictures[t]...)
		} else {
			elsewhere = append(elsewhere, pictures[t]...)
		}
	}
	return cmp.Or(shortest(here), shortest(elsewhere))
}

func shortest(all []storeEntry) string {
	if len(all) == 0 {
		return ""
	}
	return slices.MinFunc(all, func(a, b storeEntry) int { return cmp.Compare(len(a.Name), len(b.Name)) }).Image
}

// pictures lists the products of the store that have a picture, by title id.
func (p *playStation) pictures(ctx context.Context) (map[string][]storeEntry, error) {
	out := map[string][]storeEntry{}
	err := p.store(ctx, "psn", func(e storeEntry) {
		e.Image, _, _ = strings.Cut(e.Image, "?")
		if id := storeID.FindString(e.UUID); id != "" && strings.HasPrefix(e.Image, images) {
			out[id] = append(out[id], e)
		}
	})
	return out, err
}
