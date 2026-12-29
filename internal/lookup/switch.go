package lookup

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"regexp"
	"strings"

	"github.com/murilopereirame/secure-save/internal/backup"
)

const (
	eshopURL  = github + "blawar/titledb/master/US.en.json"
	eshop     = "https://img-eshop.cdn.nintendo.net/"
	maxSwitch = 512 << 20
)

var switchID = regexp.MustCompile(`^(?:0X)?(01[0-9A-F]{14})$`)

// nintendoSwitch knows Switch games by their title id, such as 0100000000010000.
type nintendoSwitch struct{ *web }

func (*nintendoSwitch) Platforms() []string { return []string{"switch"} }

func (n *nintendoSwitch) Find(ctx context.Context, games []string) (map[string]backup.Details, error) {
	wanted := map[string][]string{}
	for _, g := range games {
		if m := switchID.FindStringSubmatch(strings.ToUpper(g)); m != nil {
			wanted[m[1]] = append(wanted[m[1]], g)
		}
	}
	if len(wanted) == 0 {
		return nil, nil
	}
	body, err := n.open(ctx, eshopURL)
	if err != nil {
		return nil, err
	}
	defer body.Close()

	// The list is about 100 MB, so it is read one game at a time.
	d := json.NewDecoder(io.LimitReader(body, maxSwitch))
	if t, err := d.Token(); err != nil || t != json.Delim('{') {
		return nil, fmt.Errorf("the list of Switch games can't be read: %v", err)
	}
	out := map[string]backup.Details{}
	for d.More() {
		var game struct{ ID, Name, IconURL string }
		if _, err := d.Token(); err != nil {
			return out, err
		}
		if err := d.Decode(&game); err != nil {
			return out, err
		}
		name := strings.TrimSpace(game.Name)
		if name == "" {
			continue
		}
		for _, g := range wanted[game.ID] {
			// A game can be listed again as a "Switch 2 Edition" or a bundle. The plain one is the shortest.
			if had := out[g].Name; had != "" && len(had) <= len(name) {
				continue
			}
			found := backup.Details{Name: name}
			if strings.HasPrefix(game.IconURL, eshop) {
				found.Cover = n.cover(game.IconURL)
			}
			out[g] = found
		}
	}
	return out, nil
}
