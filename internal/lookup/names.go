package lookup

import (
	"bufio"
	"bytes"
	"context"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"regexp"
	"slices"
	"strconv"
	"strings"
)

var (
	// Homebrew spells serials in several ways, and may add to them: SLUS-20312, SLUS_203.12, BASLUS-20312SAVE.
	serialPattern    = regexp.MustCompile(`([A-Z]{4})[-_. ]?(\d{3})[._]?(\d{2})(?:\D|$)`)
	titleIDPattern   = regexp.MustCompile(`^(?:0X)?([0-9A-F]{8})$`)
	publisherPattern = regexp.MustCompile(`^[A-Z0-9]{2}$`)
	articlePattern   = regexp.MustCompile(`^(.*?), (The|A|An)( - .*)?$`)
	extraPattern     = regexp.MustCompile(`\((DLC|Theme|Avatar|Update|Demo|Trial)`)
)

// serial reads a PlayStation serial and spells it with sep between its letters and digits.
func serial(sep string) func(string) string {
	return func(game string) string {
		m := serialPattern.FindStringSubmatch(strings.ToUpper(game))
		if m == nil {
			return ""
		}
		return m[1] + sep + m[2] + m[3]
	}
}

// titleID reads the title id of an Xbox or Xbox 360 game.
func titleID(game string) string {
	if m := titleIDPattern.FindStringSubmatch(strings.ToUpper(game)); m != nil {
		return m[1]
	}
	return ""
}

// plain drops notes such as "(Europe) (En,Fr)" and "(Disc 1)" from a name, and turns "Story, The" around.
func plain(name string) string {
	short, _, _ := strings.Cut(name, " (")
	return articlePattern.ReplaceAllString(short, "$2 $1$3")
}

func lines(b []byte) *bufio.Scanner {
	s := bufio.NewScanner(bytes.NewReader(b))
	s.Buffer(nil, 1<<20)
	return s
}

func quoted(s string) string {
	if u, err := strconv.Unquote(s); err == nil {
		return u
	}
	return strings.Trim(s, `"`)
}

func ps3Names(ctx context.Context, w *web, add func(id, name string)) error {
	return errors.Join(
		datNames(ctx, w, libretro+"redump/Sony%20-%20PlayStation%203.dat", add),
		datNames(ctx, w, libretro+"no-intro/Sony%20-%20PlayStation%203%20(PSN).dat", add),
	)
}

func vitaNames(ctx context.Context, w *web, add func(id, name string)) error {
	var all map[string]string
	b, err := w.get(ctx, github+"BinaryQuantumSoul/esde-vita3k/master/game-data.json", maxList)
	if err == nil {
		err = json.Unmarshal(b, &all)
	}
	for id, name := range all {
		add(id, name)
	}
	// The other one misses many ids, but has some of its own.
	return errors.Join(err, datNames(ctx, w, libretro+"no-intro/Sony%20-%20PlayStation%20Vita.dat", add))
}

// datNames reads a libretro list by serial. Add-ons carry their game's serial but not its name.
func datNames(ctx context.Context, w *web, url string, add func(id, name string)) error {
	b, err := w.get(ctx, url, maxList)
	if err != nil {
		return err
	}
	return dat(b, func(name, serials string) {
		if extraPattern.MatchString(name) {
			return
		}
		for id := range strings.SplitSeq(serials, ",") {
			add(id, plain(name))
		}
	})
}

// dat reads the games in a libretro list, and their serials if they have any.
func dat(b []byte, each func(name, serial string)) error {
	var name, serial string
	s := lines(b)
	for s.Scan() {
		field, value, _ := strings.Cut(strings.TrimSpace(s.Text()), " ")
		switch field {
		case "game":
			name, serial = "", ""
		case "name":
			name = quoted(value)
		case "serial":
			serial = quoted(value)
		case ")":
			if name != "" {
				each(name, serial)
			}
			name = ""
		}
	}
	return s.Err()
}

func pspNames(ctx context.Context, w *web, add func(id, name string)) error {
	return onimock(ctx, w, "psp/PSP.data.json", add)
}

func ps1Names(ctx context.Context, w *web, add func(id, name string)) error {
	return onimock(ctx, w, "psx/PSX.data.json", add)
}

func onimock(ctx context.Context, w *web, file string, add func(id, name string)) error {
	b, err := w.get(ctx, github+"OniMock/Games-Thumbnail/main/"+file, maxList)
	if err != nil {
		return err
	}
	var all map[string]struct{ Title title }
	if err := json.Unmarshal(b, &all); err != nil {
		return err
	}
	for id, g := range all {
		add(id, plain(string(g.Title)))
	}
	return nil
}

// title is a name, or a list of names in several languages, of which the first is kept.
type title string

func (t *title) UnmarshalJSON(b []byte) error {
	var one string
	if json.Unmarshal(b, &one) == nil {
		*t = title(one)
		return nil
	}
	var many []string
	if err := json.Unmarshal(b, &many); err != nil {
		return err
	}
	if len(many) > 0 {
		*t = title(many[0])
	}
	return nil
}

// ps2Names reads PCSX2's list. It is YAML, but the names are on lines of their own.
func ps2Names(ctx context.Context, w *web, add func(id, name string)) error {
	b, err := w.get(ctx, github+"PCSX2/pcsx2/master/bin/resources/GameIndex.yaml", maxList)
	if err != nil {
		return err
	}
	var id, name, english string
	done := func() {
		if english != "" {
			name = english
		}
		add(id, name)
		name, english = "", ""
	}
	s := lines(b)
	for s.Scan() {
		line := s.Text()
		if line == "" || line[0] == '#' {
			continue
		}
		if line[0] != ' ' {
			done()
			id = strings.TrimSuffix(line, ":")
		} else if v, ok := strings.CutPrefix(line, "  name: "); ok {
			name = quoted(v)
		} else if v, ok := strings.CutPrefix(line, "  name-en: "); ok {
			english = quoted(v)
		}
	}
	done()
	return s.Err()
}

func xbox360Names(ctx context.Context, w *web, add func(id, name string)) error {
	b, err := w.get(ctx, github+"xenia-manager/x360db/main/games.json", maxList)
	if err != nil {
		return err
	}
	var all []struct {
		ID           string   `json:"id"`
		Alternatives []string `json:"alternative_id"`
		Title        string   `json:"title"`
	}
	if err := json.Unmarshal(b, &all); err != nil {
		return err
	}
	for _, g := range all {
		add(g.ID, g.Title)
	}
	for _, g := range all {
		for _, id := range g.Alternatives {
			add(id, g.Title)
		}
	}
	return nil
}

func xboxNames(ctx context.Context, w *web, add func(id, name string)) error {
	var games []struct{ Title, Serial string }
	b, err := w.get(ctx, github+"igiteam/xbox-covers/master/xboxgames.json", maxList)
	if err == nil {
		err = json.Unmarshal(b, &games)
	}
	for _, g := range games {
		add(g.Serial, g.Title)
	}
	// This one also has demos and compilations. Its keys start with the number on the disc.
	var discs map[string]struct{ Name string }
	b, derr := w.get(ctx, github+"MobCat/MobCats-original-xbox-game-list/main/redump-xbox-info.json", maxList)
	if derr == nil {
		derr = json.Unmarshal(b, &discs)
	}
	for _, key := range slices.Sorted(maps.Keys(discs)) {
		if len(key) < 5 {
			continue
		}
		if n, err := strconv.ParseUint(key[2:5], 10, 16); err == nil {
			add(fmt.Sprintf("%X%04X", key[:2], n), discs[key].Name)
		}
	}
	return errors.Join(err, derr)
}

// xboxPicture finds a cover by the number on the disc, which the title id is made of: 4D530004 is MS-004.
func xboxPicture(id string) string {
	b, err := hex.DecodeString(id)
	if err != nil || len(b) != 4 || !publisherPattern.Match(b[:2]) {
		return ""
	}
	return fmt.Sprintf("%sigiteam/xbox-covers/master/titles/%s/%03d/cover_front.jpg", github, b[:2], int(b[2])<<8|int(b[3]))
}
