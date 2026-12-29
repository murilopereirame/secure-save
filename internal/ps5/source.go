package ps5

import (
	"archive/zip"
	"context"
	"errors"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"time"

	"github.com/murilopereirame/secure-save/internal/backup"
	"github.com/murilopereirame/secure-save/internal/store"
)

// SourceID names this source in the state, the API and the versions it made.
const SourceID = "ps5upload"

// Source feeds the saves that ps5upload copied off a PS5 into the backup.
type Source struct {
	Client     *Client
	Store      *store.Store
	SavesDir   string // where ps5upload writes backups; the same path in both containers
	RestoreDir string // where it finds the ones to put back; also the same in both
}

var (
	_ backup.Source   = (*Source)(nil)
	_ backup.Restorer = (*Source)(nil)
	_ backup.Library  = (*Source)(nil)

	// <TITLE>_user<8 hex>_<YYYY-MM-DD_HHMMSS>[_tag].zip, the time in UTC.
	backupName = regexp.MustCompile(`^([A-Z0-9]{4,16})_user([0-9a-f]{8})_(\d{4}-\d{2}-\d{2}_\d{6})(?:_[a-z]+)?\.zip$`)

	// ErrNoConsole is returned until the person chose their PS5.
	ErrNoConsole = errors.New("choose your PS5 first")
)

// settled is how long a file must be left alone before it counts as complete.
const settled = 5 * time.Second

func (s *Source) ID() string       { return SourceID }
func (s *Source) Platform() string { return "ps5" }

// Console is the address of the chosen PS5.
func (s *Source) Console() string { return s.Store.Get().Consoles[SourceID] }

func (s *Source) console() (string, error) {
	if c := s.Console(); c != "" {
		return c, nil
	}
	return "", ErrNoConsole
}

// Choose backs up the PS5 at ip from now on, every interval minutes.
func (s *Source) Choose(ctx context.Context, ip string, interval int) error {
	old := s.Console()
	if err := s.Client.Enable(ctx, ip, s.SavesDir, interval); err != nil {
		return err
	}
	if old != "" && old != ip {
		if err := s.Client.Skip(ctx, old); err != nil {
			return err
		}
	}
	return s.Store.Update(func(st *store.State) error {
		if st.Consoles == nil {
			st.Consoles = map[string]string{}
		}
		st.Consoles[SourceID] = ip
		return nil
	})
}

// Collect has ps5upload copy the changed saves now and waits for it.
func (s *Source) Collect(ctx context.Context) error {
	if _, err := s.console(); err != nil {
		return nil // not set up is not a failure
	}
	ctx, cancel := context.WithTimeout(ctx, 30*time.Minute)
	defer cancel()
	before, err := s.Client.Backups(ctx)
	if err != nil {
		return err
	}
	if err := s.Client.Collect(ctx); err != nil {
		return err
	}
	started := time.Now()
	for {
		select {
		case <-ctx.Done():
			return errors.New("ps5upload took too long to copy the saves")
		case <-time.After(time.Second):
		}
		now, err := s.Client.Backups(ctx)
		if err != nil {
			return err
		}
		if now.Status.Running {
			continue
		}
		if now.Status.LastAt == before.Status.LastAt {
			// Not started yet, or it had nothing it could do.
			if time.Since(started) < 10*time.Second {
				continue
			}
			return nil
		}
		if now.Status.LastError != "" {
			return errors.New("ps5upload: " + now.Status.LastError)
		}
		// Pending leaves files alone until they are settled.
		select {
		case <-ctx.Done():
		case <-time.After(settled + time.Second):
		}
		return ctx.Err()
	}
}

// Pending lists the complete backups in the shared folder.
func (s *Source) Pending() ([]backup.Item, error) {
	var out []backup.Item
	err := filepath.WalkDir(s.SavesDir, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			if errors.Is(err, fs.ErrNotExist) {
				return nil
			}
			return err
		}
		m := backupName.FindStringSubmatch(d.Name())
		if m == nil || !d.Type().IsRegular() {
			return nil
		}
		fi, err := d.Info()
		if err != nil || time.Since(fi.ModTime()) < settled {
			return nil
		}
		at, err := time.Parse("2006-01-02_150405", m[3])
		if err != nil {
			return nil
		}
		out = append(out, backup.Item{
			Save: backup.Save{Platform: "ps5", Game: m[1], Profile: m[2], File: d.Name(), Saved: at, Source: SourceID},
			Path: path, Size: fi.Size(),
		})
		return nil
	})
	return out, err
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
	m := backupName.FindStringSubmatch(v.File)
	if m == nil {
		return errors.New("this version was not made by ps5upload")
	}
	user, err := parseUser(m[2])
	if err != nil {
		return err
	}
	folder, err := s.Client.SavePath(ctx, ip, v.Game, user)
	if err != nil {
		return err
	}
	file := filepath.Join(s.RestoreDir, v.File)
	f, err := os.OpenFile(file, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	defer os.Remove(file)
	err = content(f)
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		return err
	}
	z, err := zip.OpenReader(file)
	if err != nil {
		return errors.New("the stored backup is damaged")
	}
	z.Close()
	return s.Client.Restore(ctx, ip, v.Game, file, folder, user)
}
