// Package backup turns saves from any console into versions in the cloud.
//
// Saves come in two ways: devices push them over HTTP (see Inbox), and sources, such as
// ps5upload, are asked for them. Everything after that is the same for every console.
package backup

import (
	"context"
	"errors"
	"io"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/murilopereirame/secure-save/internal/restic"
)

// Save says what a file is a save of.
type Save struct {
	Platform string    `json:"platform"`
	Game     string    `json:"game"`
	Profile  string    `json:"profile"`
	File     string    `json:"file"`
	Saved    time.Time `json:"saved"`
	Source   string    `json:"source"`
	SHA256   string    `json:"sha256,omitempty"`
}

// GameKey names a game across platforms.
func (s Save) GameKey() string { return s.Platform + "/" + s.Game }

func (s Save) key() string { return strings.Join([]string{s.Platform, s.Game, s.Profile, s.File}, "/") }

// Item is a save waiting to be stored.
type Item struct {
	Save
	Path string
	Size int64
	// Done is called once the save is safely stored. It may be nil.
	Done func()
}

// Version is a stored save.
type Version struct {
	Save
	ID    string `json:"id"`
	Size  int64  `json:"size"`
	Added int64  `json:"added"`
	path  string
}

// Source brings saves in from a console that can't push them itself.
//
// To support another console this way, implement Source (and Restorer or Library where the
// console allows it) and pass it to New.
type Source interface {
	ID() string
	// Collect fetches changed saves from the console now and returns when that is done.
	Collect(ctx context.Context) error
	// Pending lists the saves on disk. Ones already stored are skipped by their file name, so a
	// source must give every version its own.
	Pending() ([]Item, error)
}

// Restorer is a Source that can also put a version back on the console.
type Restorer interface {
	Restore(ctx context.Context, v Version, content func(io.Writer) error) error
}

// Library is a Source that knows its games' names and pictures.
type Library interface {
	Platform() string
	Names(ctx context.Context) (map[string]string, error)
	Cover(ctx context.Context, game string) ([]byte, error)
}

var (
	platformPattern = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{0,19}$`)
	idPattern       = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]{0,63}$`)
	filePattern     = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9 ._()\[\]-]{0,119}$`)
)

// ValidPlatform reports whether p can name a platform, such as "xbox360".
func ValidPlatform(p string) bool { return platformPattern.MatchString(p) }

// ValidGame reports whether g can be a game's id.
func ValidGame(g string) bool { return idPattern.MatchString(g) && !strings.Contains(g, "..") }

// Validate checks names that end up in paths and tags.
func (s Save) Validate() error {
	switch {
	case !ValidPlatform(s.Platform):
		return errors.New("platform must be 1 to 20 lower-case letters, digits or dashes")
	case !ValidGame(s.Game):
		return errors.New("game must be 1 to 64 letters, digits, dots, dashes or underscores")
	case !ValidGame(s.Profile):
		return errors.New("profile must be 1 to 64 letters, digits, dots, dashes or underscores")
	case !filePattern.MatchString(s.File) || strings.Contains(s.File, ".."):
		return errors.New("file must be a plain file name of at most 120 characters")
	}
	return nil
}

func (s Save) tags() []string {
	t := []string{
		"platform=" + s.Platform, "game=" + s.Game, "profile=" + s.Profile, "file=" + s.File,
		"saved=" + s.Saved.UTC().Format(time.RFC3339), "source=" + s.Source,
	}
	if s.SHA256 != "" {
		t = append(t, "sha256="+s.SHA256)
	}
	return t
}

// version reads a snapshot back. Snapshots made by something else are not ours to show.
func version(s restic.Snapshot) (Version, bool) {
	v := Version{ID: s.ID}
	for _, t := range s.Tags {
		k, val, _ := strings.Cut(t, "=")
		switch k {
		case "platform":
			v.Platform = val
		case "game":
			v.Game = val
		case "profile":
			v.Profile = val
		case "file":
			v.File = val
		case "source":
			v.Source = val
		case "sha256":
			v.SHA256 = val
		case "saved":
			v.Saved, _ = time.Parse(time.RFC3339, val)
		}
	}
	if v.Validate() != nil || len(s.Paths) != 1 {
		return Version{}, false
	}
	if v.Saved.IsZero() {
		v.Saved = s.Time
	}
	if s.Summary != nil {
		v.Size, v.Added = s.Summary.TotalBytes, s.Summary.DataAdded
	}
	v.path = s.Paths[0]
	return v, true
}

func newestFirst(v []Version) {
	slices.SortStableFunc(v, func(a, b Version) int { return b.Saved.Compare(a.Saved) })
}
