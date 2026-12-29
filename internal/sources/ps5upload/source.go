// Package ps5upload pulls saves off a PS5 through ps5upload's HTTP API.
package ps5upload

import (
	"archive/zip"
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/netip"
	"os"
	"path"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/murilopereirame/secure-save/internal/backup"
	"github.com/murilopereirame/secure-save/internal/store"
)

const (
	id           = "ps5upload"
	defaultEvery = 10 // minutes
	// settled is how long a save must be left alone before it counts as complete, as in ps5upload.
	settled = 3 * time.Minute
)

// Source backs up the saves on a PS5.
type Source struct {
	Client *Client
	Store  *store.Store

	mu     sync.Mutex
	asked  time.Time
	offers []backup.Offer
}

var (
	_ backup.Source       = (*Source)(nil)
	_ backup.Configurable = (*Source)(nil)
	_ backup.Finder       = (*Source)(nil)
	_ backup.Restorer     = (*Source)(nil)
	_ backup.Library      = (*Source)(nil)

	titlePattern = regexp.MustCompile(`^[A-Z0-9]{4,16}$`)
	// PS5 saves, and those of PS4 games on a PS5. Emulators keep theirs elsewhere.
	folderPattern = regexp.MustCompile(`^/user/home/[0-9a-f]{8}/savedata(_prospero)?/[A-Z0-9]+$`)

	errNoConsole = errors.New("choose your PS5 first")
	errWritten   = errors.New("the game wrote to this save while it was copied: close the game")
)

// New makes the source when PS5UPLOAD_URL is set, and nil otherwise.
func New(st *store.Store) backup.Source {
	addr := os.Getenv("PS5UPLOAD_URL")
	if addr == "" {
		return nil
	}
	return &Source{Client: &Client{URL: addr, HTTP: &http.Client{}}, Store: st}
}

// Info implements backup.Source.
func (s *Source) Info() backup.Info {
	return backup.Info{ID: id, Name: "PlayStation 5", Platform: "ps5", Help: "Turn the PS5 on, with the ps5upload payload running on it."}
}

func (s *Source) console() (string, error) {
	if c := s.Store.Source(id)["console"]; c != "" {
		return c, nil
	}
	return "", errNoConsole
}

func (s *Source) every() int {
	if n, err := strconv.Atoi(s.Store.Source(id)["interval"]); err == nil {
		return n
	}
	return defaultEvery
}

// Settings implements backup.Configurable.
func (s *Source) Settings(ctx context.Context) backup.Settings {
	ip, _ := s.console()
	out := backup.Settings{Ready: ip != "", Fields: []backup.Field{
		{Key: "console", Label: "Address", Value: ip, Placeholder: "192.168.1.50", Find: true},
		{Key: "interval", Label: "Look for new saves every (minutes)", Value: strconv.Itoa(s.every()), Number: true, Min: 5, Max: 1440},
	}}
	if out.Ready {
		out.Summary = fmt.Sprintf("%s, through ps5upload, every %d minutes", ip, s.every())
	}
	if err := s.Client.Alive(ctx); err != nil {
		out.Error = err.Error()
	}
	return out
}

// Configure backs up the PS5 at the given address from now on.
func (s *Source) Configure(ctx context.Context, values map[string]string) error {
	ip, err := netip.ParseAddr(strings.TrimSpace(values["console"]))
	if err != nil || !ip.Is4() || !ip.IsPrivate() {
		return backup.Invalid("enter your PS5's address on your home network, such as 192.168.1.50")
	}
	every, err := strconv.Atoi(values["interval"])
	if err != nil || every < 5 || every > 1440 {
		return backup.Invalid("choose between 5 minutes and a day")
	}
	if _, err := s.Client.Saves(ctx, ip.String()); err != nil {
		return atConsole(err)
	}
	s.mu.Lock()
	s.asked, s.offers = time.Time{}, nil
	s.mu.Unlock()
	return s.Store.SetSource(id, map[string]string{"console": ip.String(), "interval": strconv.Itoa(every)})
}

// atConsole tells a console that is off from other trouble.
func atConsole(err error) error {
	var r *refusal
	if errors.As(err, &r) && r.status == http.StatusBadGateway {
		slog.Info("no answer from the PS5", "error", r.text)
		return errConsole
	}
	return err
}

// Find looks for a PS5 on the network.
func (s *Source) Find(ctx context.Context) ([]backup.Found, error) {
	all, err := s.Client.Discover(ctx)
	var out []backup.Found
	for _, c := range all {
		if c.Likely || c.Ready {
			out = append(out, backup.Found{Value: c.IP, Name: c.Name})
		}
	}
	return out, err
}

// Offers lists the saves of games that are closed. The PS5 is only asked every so often.
func (s *Source) Offers(ctx context.Context, now bool) ([]backup.Offer, error) {
	ip, err := s.console()
	if err != nil {
		return nil, nil // not set up is not a failure
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if !now && time.Since(s.asked) < time.Duration(s.every())*time.Minute {
		return s.offers, nil
	}
	saves, err := s.Client.Saves(ctx, ip)
	var running map[string]bool
	if err == nil {
		running, err = s.Client.Running(ctx, ip)
	}
	if err != nil {
		if err = atConsole(err); err == errConsole && !now {
			s.asked = time.Now()
			return s.offers, nil // a console is off most of the time
		}
		return nil, err
	}
	s.asked, s.offers = time.Now(), nil
	for _, e := range saves {
		if !titlePattern.MatchString(e.Title) || !folderPattern.MatchString(e.Path) || path.Base(e.Path) != e.Title || e.Time <= 0 {
			continue
		}
		if running[e.Title] || !quiet(e) {
			continue
		}
		at := time.Unix(e.Time, 0).UTC()
		s.offers = append(s.offers, backup.Offer{
			Save: backup.Save{
				Game: e.Title, Profile: fmt.Sprintf("%08x", uint32(e.User)), Saved: at,
				File: fmt.Sprintf("%s_user%08x_%s.zip", e.Title, uint32(e.User), at.Format("2006-01-02_150405")),
			},
			Size: e.Size,
			Open: func(ctx context.Context) (io.ReadCloser, error) { return s.open(ctx, ip, e) },
		})
	}
	return s.offers, nil
}

// quiet reports whether a save was left alone for a while. One from the far future can't be told
// by its time.
func quiet(e entry) bool {
	age := time.Since(time.Unix(e.Time, 0))
	return age >= settled || age < -24*time.Hour
}

// open copies a save off the console, as the zip that ps5upload itself makes. The files in it stay
// encrypted by the console.
func (s *Source) open(ctx context.Context, ip string, e entry) (io.ReadCloser, error) {
	root, files, err := s.contents(ctx, ip, e.Path)
	if err != nil {
		return nil, atConsole(err)
	}
	if len(files) == 0 {
		return nil, errors.New("the save is empty")
	}
	note, err := s.Client.Note(ctx, ip, uint32(e.User))
	if err != nil {
		return nil, err
	}
	r, w := io.Pipe()
	go func() { w.CloseWithError(atConsole(s.pack(ctx, ip, e, root, files, note, w))) }()
	return r, nil
}

func (s *Source) pack(ctx context.Context, ip string, e entry, root string, files []file, note string, w io.Writer) error {
	z := zip.NewWriter(w)
	if err := z.SetComment(note); err != nil {
		return err
	}
	if _, err := z.Create(e.Title + "/"); err != nil {
		return err
	}
	for _, f := range files {
		// Stored, not compressed: encrypted files don't shrink, and restic finds what did not change.
		part, err := z.CreateHeader(&zip.FileHeader{Name: e.Title + "/" + f.Name, Method: zip.Store})
		if err != nil {
			return err
		}
		content, err := s.Client.Read(ctx, ip, root+"/"+f.Name)
		if err != nil {
			return err
		}
		n, err := io.Copy(part, content)
		content.Close()
		if err != nil {
			return err
		}
		if n != f.Size {
			return errWritten
		}
	}
	// Half an old and half a new save is no backup.
	_, after, err := s.contents(ctx, ip, e.Path)
	if err != nil {
		return err
	}
	running, err := s.Client.Running(ctx, ip)
	if err != nil {
		return err
	}
	if !slices.Equal(files, after) || running[e.Title] {
		return errWritten
	}
	return z.Close()
}

// contents lists the files of a save, as ps5upload keeps them: those in the folder and in its
// sce_sys folder. Some games wrap theirs in folders of their own.
func (s *Source) contents(ctx context.Context, ip, folder string) (root string, files []file, err error) {
	for range 4 {
		all, err := s.Client.List(ctx, ip, folder)
		if err != nil {
			return "", nil, err
		}
		files = files[:0]
		var folders []string
		for _, f := range all {
			switch {
			case f.Name == "" || f.Name == "." || f.Name == ".." || strings.ContainsAny(f.Name, "/\\"):
			case f.Kind == "file":
				files = append(files, f)
			case f.Kind == "dir":
				folders = append(folders, f.Name)
			}
		}
		if len(files) == 0 && len(folders) == 1 && folders[0] != "sce_sys" {
			folder += "/" + folders[0]
			continue
		}
		if len(files) > 0 && slices.Contains(folders, "sce_sys") {
			system, err := s.Client.List(ctx, ip, folder+"/sce_sys")
			if err != nil {
				return "", nil, err
			}
			for _, f := range system {
				if f.Kind == "file" && !strings.ContainsAny(f.Name, "/\\") {
					f.Name = "sce_sys/" + f.Name
					files = append(files, f)
				}
			}
		}
		slices.SortFunc(files, func(a, b file) int { return strings.Compare(a.Name, b.Name) })
		return folder, files, nil
	}
	return folder, nil, nil
}

// Names lists what the games on the console are called.
func (s *Source) Names(ctx context.Context) (map[string]string, error) {
	ip, err := s.console()
	if err != nil {
		return nil, err
	}
	return s.Client.Titles(ctx, ip)
}

// Cover fetches a game's picture from the console.
func (s *Source) Cover(ctx context.Context, game string) ([]byte, error) {
	ip, err := s.console()
	if err != nil {
		return nil, err
	}
	return s.Client.Cover(ctx, ip, game)
}

// Restore puts a version back on the PS5.
func (s *Source) Restore(ctx context.Context, v backup.Version, content func(io.Writer) error) error {
	ip, err := s.console()
	if err != nil {
		return err
	}
	saves, err := s.Client.Saves(ctx, ip)
	if err != nil {
		return atConsole(err)
	}
	i := slices.IndexFunc(saves, func(e entry) bool {
		return e.Title == v.Game && fmt.Sprintf("%08x", uint32(e.User)) == v.Profile && folderPattern.MatchString(e.Path)
	})
	if i < 0 {
		return errors.New("the PS5 has no save of this game for that user yet: start the game once and save, then try again")
	}
	running, err := s.Client.Running(ctx, ip)
	if err != nil {
		return atConsole(err)
	}
	if running[v.Game] {
		return errors.New("the game is running on the PS5: close it, then try again")
	}
	if !quiet(saves[i]) {
		return fmt.Errorf("the save on the PS5 was written less than %d minutes ago and is not backed up yet: try again in a moment", int(settled.Minutes()))
	}
	upload, file, err := s.Client.Upload(ctx, v.File, content)
	if err != nil {
		return err
	}
	if err := s.Client.Restore(ctx, ip, saves[i], file); err != nil {
		// The upload stays: ps5upload keeps the save it was replacing next to it, for a week.
		return err
	}
	if err := s.Client.Discard(ctx, upload); err != nil {
		slog.Warn("ps5upload kept an uploaded file", "error", err)
	}
	return nil
}
