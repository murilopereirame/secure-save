package backup

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"time"

	"github.com/murilopereirame/secure-save/internal/auth"
)

// Inbox holds saves that were sent or downloaded until they are in the cloud. Each has a folder with the file
// and a description, so nothing accepted is lost when the app restarts.
type Inbox struct {
	dir, tmp string
}

const describedIn = "save.json"

// OpenInbox prepares the inbox in the data folder.
func OpenInbox(data string) (*Inbox, error) {
	in := &Inbox{dir: filepath.Join(data, "inbox"), tmp: filepath.Join(data, "tmp")}
	// Whatever is in tmp was cut off half way.
	if err := os.RemoveAll(in.tmp); err != nil {
		return nil, err
	}
	for _, d := range []string{in.dir, in.tmp} {
		if err := os.MkdirAll(d, 0o700); err != nil {
			return nil, err
		}
	}
	return in, nil
}

// ErrEmpty is returned for an upload without content.
var ErrEmpty = errors.New("the save is empty")

// receive writes content to disk. When keep says no, given the content's hash, the save is dropped
// and added is false.
func (in *Inbox) receive(s Save, content io.Reader, keep func(sha string) bool) (added bool, err error) {
	name := auth.Token(12)
	work := filepath.Join(in.tmp, name)
	if err := os.Mkdir(work, 0o700); err != nil {
		return false, err
	}
	defer os.RemoveAll(work)
	f, err := os.OpenFile(filepath.Join(work, s.File), os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err != nil {
		return false, err
	}
	h := sha256.New()
	n, err := io.Copy(io.MultiWriter(f, h), content)
	if err == nil {
		err = f.Sync()
	}
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		return false, err
	}
	if n == 0 {
		return false, ErrEmpty
	}
	s.SHA256 = hex.EncodeToString(h.Sum(nil))
	if !keep(s.SHA256) {
		return false, nil
	}
	b, err := json.Marshal(s)
	if err != nil {
		return false, err
	}
	if err := os.WriteFile(filepath.Join(work, describedIn), b, 0o600); err != nil {
		return false, err
	}
	return true, os.Rename(work, filepath.Join(in.dir, name))
}

func (in *Inbox) pending() ([]Item, error) {
	dirs, err := os.ReadDir(in.dir)
	if err != nil {
		return nil, err
	}
	var out []Item
	for _, d := range dirs {
		dir := filepath.Join(in.dir, d.Name())
		b, err := os.ReadFile(filepath.Join(dir, describedIn))
		if err != nil {
			continue
		}
		var s Save
		if json.Unmarshal(b, &s) != nil || s.Validate() != nil {
			continue
		}
		path := filepath.Join(dir, s.File)
		fi, err := os.Lstat(path)
		if err != nil || !fi.Mode().IsRegular() {
			continue
		}
		out = append(out, Item{Save: s, Path: path, Size: fi.Size(), done: func() { _ = os.RemoveAll(dir) }})
	}
	return out, nil
}

// clampSaved keeps a console's clock from putting a save in the future or before consoles existed.
func clampSaved(t, now time.Time) time.Time {
	if t.After(now) || t.Year() < 1995 {
		return now
	}
	return t
}
