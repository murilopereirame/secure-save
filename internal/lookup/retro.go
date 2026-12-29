package lookup

import (
	"bytes"
	"cmp"
	"context"
	"encoding/hex"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"unicode"

	"github.com/murilopereirame/secure-save/internal/backup"
)

const (
	libretro   = github + "libretro/libretro-database/master/metadat/"
	thumbnails = github + "libretro-thumbnails/"
	maxTries   = 4 // covers to try for a game that came out in several regions
)

var (
	codePattern  = regexp.MustCompile(`^(?:[A-Z0-9]{2}-)?([A-Z0-9]{4})(?:[A-Z0-9]{2})?(?:-.*)?$`)
	hexPattern   = regexp.MustCompile(`^(?:0001000[0-9A-F])?([0-9A-F]{8})$`)
	discPattern  = regexp.MustCompile(`(?:^|-)([A-Z0-9]{4})(?:-|$)`)
	filePattern  = regexp.MustCompile(`(?i)\.(?:[a-z][a-z0-9]{2}|gb|md)$`)
	lesserRegexp = regexp.MustCompile(`\((?:Beta|Proto|Demo|Sample|Kiosk|Pirate|Unl|Hack|Aftermarket|Virtual|Rev|Alt|LodgeNet)`)
	unsafeName   = regexp.MustCompile("[&*/:`<>?\\\\|\"]")
)

// retro knows older consoles from the lists and box art of libretro, which RetroArch uses. Games
// are found by the code inside them, where the console has one, or else by their name.
type retro struct {
	*web
	platform string
	system   string // libretro's name for the console
	lists    string // the folder of its list
	codes    bool   // whether games have a code of four characters, such as RMGE
}

func (r *retro) Platforms() []string { return []string{r.platform} }

func (r *retro) Find(ctx context.Context, games []string) (map[string]backup.Details, error) {
	b, err := r.get(ctx, libretro+r.lists+"/"+url.PathEscape(r.system)+".dat", maxList)
	if err != nil {
		return nil, err
	}
	codes, names := map[string][]string{}, map[string][]string{}
	note := func(m map[string][]string, key, name string) {
		if key != "" && !slices.Contains(m[key], name) {
			m[key] = append(m[key], name)
		}
	}
	err = dat(b, func(name, serial string) {
		if extraPattern.MatchString(name) {
			return
		}
		note(names, nameKey(name), name)
		note(names, nameKey(plain(name)), name)
		if m := discPattern.FindStringSubmatch(serial); r.codes && m != nil {
			note(codes, m[1], name)
		}
	})
	if err != nil {
		return nil, err
	}
	out := map[string]backup.Details{}
	for _, g := range games {
		var all []string
		if r.codes {
			all = codes[gameCode(g)]
		}
		if all == nil {
			all = names[nameKey(filePattern.ReplaceAllString(g, ""))]
		}
		if all == nil {
			continue
		}
		all = slices.Clone(all)
		slices.SortStableFunc(all, func(a, b string) int { return cmp.Compare(rank(a), rank(b)) })
		name := plain(all[0])
		// The art may only exist for another region.
		for _, n := range names[nameKey(name)] {
			if !slices.Contains(all, n) {
				all = append(all, n)
			}
		}
		out[g] = backup.Details{Name: name, Cover: r.boxArt(all[:min(len(all), maxTries)])}
	}
	return out, nil
}

// boxArt is the first picture there is of these names.
func (r *retro) boxArt(names []string) func(context.Context) ([]byte, error) {
	folder := thumbnails + strings.ReplaceAll(r.system, " ", "_") + "/master/Named_Boxarts/"
	return func(ctx context.Context) ([]byte, error) {
		for _, n := range names {
			file := unsafeName.ReplaceAllString(n, "_") + ".png"
			b, err := r.cover(folder + url.PathEscape(file))(ctx)
			if err == nil && len(b) < 300 && bytes.HasSuffix(b, []byte(".png")) && !bytes.ContainsAny(b, "/\n") {
				// A link to the same picture under another name.
				b, err = r.cover(folder + url.PathEscape(string(b)))(ctx)
			}
			if b != nil || err != nil {
				return b, err
			}
		}
		return nil, nil
	}
}

// gameCode reads the four characters that name a Nintendo game: RMGE, RMGE01, 01-GMSE-file, or
// the same in hexadecimal, as in the folders of a Wii: 524d4745 or 00010000524d4745.
func gameCode(game string) string {
	game = strings.ToUpper(game)
	if m := hexPattern.FindStringSubmatch(game); m != nil {
		b, _ := hex.DecodeString(m[1])
		return string(b)
	}
	if m := codePattern.FindStringSubmatch(game); m != nil {
		return m[1]
	}
	return ""
}

// nameKey spells a name so that "The Legend of Zelda", "Legend of Zelda, The" and "legend_of_zelda" are the same.
func nameKey(name string) string {
	words := strings.FieldsFunc(strings.ToLower(name), func(r rune) bool { return !unicode.IsLetter(r) && !unicode.IsDigit(r) })
	words = slices.DeleteFunc(words, func(w string) bool { return w == "the" || w == "and" })
	return strings.Join(words, "")
}

// rank puts the usual release of a game first.
func rank(name string) int {
	n := 2
	switch {
	case strings.Contains(name, "USA"), strings.Contains(name, "(World"):
		n = 0
	case strings.Contains(name, "Europe"):
		n = 1
	}
	return n + 10*len(lesserRegexp.FindAllString(name, -1))
}
