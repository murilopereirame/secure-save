package lookup

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"strconv"
	"strings"

	"github.com/murilopereirame/secure-save/internal/backup"
)

const (
	steamImages = "https://shared.akamai.steamstatic.com/"
	steamApps   = steamImages + "store_item_assets/steam/apps/"
)

// steam knows PC games by their number on Steam, such as 367520, or by their name.
type steam struct{ *web }

func (*steam) Platforms() []string { return []string{"pc"} }

func (s *steam) Find(ctx context.Context, games []string) (map[string]backup.Details, error) {
	keys := map[string][]string{}
	for _, g := range games {
		if key := nameKey(g); key != "" {
			keys[key] = append(keys[key], g)
		}
	}
	out, best := map[string]backup.Details{}, map[string]int{}
	err := s.store(ctx, "steam", func(e storeEntry) {
		app, err := strconv.Atoi(e.UUID)
		if err != nil || app < 1 {
			return
		}
		keep := func(g string, order int) {
			if had, ok := best[g]; ok && had <= order {
				return
			}
			best[g] = order
			out[g] = backup.Details{Name: strings.TrimSpace(e.Name), Cover: s.art(e)}
		}
		for _, g := range keys[e.UUID] {
			keep(g, 0) // its number says it exactly
		}
		for _, g := range keys[nameKey(e.Name)] {
			keep(g, app) // of games with the same name, the oldest
		}
	})
	return out, err
}

// art is the tall cover, or the wide picture that every game has.
func (s *steam) art(e storeEntry) func(context.Context) ([]byte, error) {
	return func(ctx context.Context) ([]byte, error) {
		b, err := s.cover(steamApps + e.UUID + "/library_600x900.jpg")(ctx)
		if b != nil || err != nil || !strings.HasPrefix(e.Image, steamImages) {
			return b, err
		}
		return s.cover(e.Image)(ctx)
	}
}

// storeEntry is a game in one of the store lists.
type storeEntry struct{ Name, Image, UUID string }

const (
	stores   = github + "Ephellon/game-store-catalog/main/"
	maxStore = 256 << 20
)

// store reads the list of a store, a line at a time as it can be long.
func (w *web) store(ctx context.Context, name string, each func(storeEntry)) error {
	// Its author plans to rename the files to .jsonl.
	body, err := w.open(ctx, stores+name+"/!.json")
	if errors.Is(err, errMissing) {
		body, err = w.open(ctx, stores+name+"/!.jsonl")
	}
	if err != nil {
		return err
	}
	defer body.Close()
	some := false
	s := bufio.NewScanner(io.LimitReader(body, maxStore))
	s.Buffer(nil, 1<<20)
	for s.Scan() {
		if e, ok := storeLine(s.Bytes()); ok {
			some = true
			each(e)
		}
	}
	if s.Err() == nil && !some {
		return errors.New("the list of the " + name + " store can't be read")
	}
	return s.Err()
}

// storeLine reads a line of a store's list, which is a ["name", {…}] pair.
func storeLine(line []byte) (e storeEntry, ok bool) {
	var pair []json.RawMessage
	line = bytes.TrimSuffix(bytes.TrimSpace(line), []byte(","))
	if json.Unmarshal(line, &pair) != nil || len(pair) != 2 || json.Unmarshal(pair[1], &e) != nil {
		return e, false
	}
	return e, true
}
