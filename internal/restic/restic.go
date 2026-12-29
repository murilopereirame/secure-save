// Package restic runs the restic program. Arguments are always passed as a list, never through a
// shell, and passwords go in the environment, never on the command line.
package restic

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"regexp"
	"strings"
	"time"
)

// Repo is a restic repository behind rclone's restic server.
type Repo struct {
	Bin      string
	URL      string // rest:http://host:port/
	User     string
	Pass     string
	Password string
	CacheDir string
	TmpDir   string
}

// Snapshot is one backed-up version.
type Snapshot struct {
	ID      string    `json:"id"`
	Time    time.Time `json:"time"`
	Paths   []string  `json:"paths"`
	Tags    []string  `json:"tags"`
	Summary *struct {
		DataAdded  int64 `json:"data_added_packed"`
		TotalBytes int64 `json:"total_bytes_processed"`
	} `json:"summary"`
}

var (
	ErrNoRepo        = errors.New("no backup repository there")
	ErrWrongPassword = errors.New("wrong encryption password")
	idPattern        = regexp.MustCompile(`^[0-9a-f]{64}$`)
)

// ValidID reports whether id is a full snapshot id.
func ValidID(id string) bool { return idPattern.MatchString(id) }

func (r *Repo) command(ctx context.Context, args ...string) *exec.Cmd {
	c := exec.CommandContext(ctx, r.Bin, args...)
	c.Env = []string{
		"RESTIC_REPOSITORY=" + r.URL,
		"RESTIC_REST_USERNAME=" + r.User,
		"RESTIC_REST_PASSWORD=" + r.Pass,
		"RESTIC_PASSWORD=" + r.Password,
		"RESTIC_CACHE_DIR=" + r.CacheDir,
		"TMPDIR=" + r.TmpDir,
		"HOME=" + r.TmpDir,
		"PATH=" + os.Getenv("PATH"),
	}
	// Interrupt first, so restic can remove its lock.
	c.Cancel = func() error { return c.Process.Signal(os.Interrupt) }
	c.WaitDelay = 15 * time.Second
	return c
}

func (r *Repo) run(ctx context.Context, stdout io.Writer, args ...string) error {
	var errb bytes.Buffer
	c := r.command(ctx, args...)
	c.Stdout, c.Stderr = stdout, &errb
	return explain(c.Run(), errb.String())
}

func explain(err error, stderr string) error {
	if err == nil {
		return nil
	}
	var ee *exec.ExitError
	if errors.As(err, &ee) {
		switch ee.ExitCode() {
		case 10:
			return ErrNoRepo
		case 12:
			return ErrWrongPassword
		}
	}
	msg := strings.TrimSpace(stderr)
	if i := strings.LastIndexByte(msg, '\n'); i >= 0 {
		msg = msg[i+1:]
	}
	var j struct {
		Message string `json:"message"`
	}
	if json.Unmarshal([]byte(msg), &j) == nil && j.Message != "" {
		msg = j.Message
	}
	if msg == "" {
		return fmt.Errorf("restic: %w", err)
	}
	return fmt.Errorf("restic: %s", msg)
}

// Exists opens the repository: nil, ErrNoRepo, ErrWrongPassword or another error.
func (r *Repo) Exists(ctx context.Context) error {
	return r.run(ctx, io.Discard, "cat", "config", "--no-lock", "--json")
}

// Init creates the repository.
func (r *Repo) Init(ctx context.Context) error {
	return r.run(ctx, io.Discard, "init", "--json")
}

// Unlock removes locks left by a stopped run. Locks still in use stay.
func (r *Repo) Unlock(ctx context.Context) error {
	return r.run(ctx, io.Discard, "unlock")
}

// Check verifies the repository's structure.
func (r *Repo) Check(ctx context.Context) error {
	return r.run(ctx, io.Discard, "check", "--no-lock")
}

// Snapshots lists every version.
func (r *Repo) Snapshots(ctx context.Context) ([]Snapshot, error) {
	var b bytes.Buffer
	if err := r.run(ctx, &b, "snapshots", "--json", "--no-lock"); err != nil {
		return nil, err
	}
	var out []Snapshot
	return out, json.Unmarshal(b.Bytes(), &out)
}

// Backup stores one file and returns how many bytes were uploaded.
func (r *Repo) Backup(ctx context.Context, path string, tags []string, progress func(fraction float64)) (int64, error) {
	args := []string{"backup", "--json", "--host", "secure-save", "--group-by", "tags"}
	for _, t := range tags {
		args = append(args, "--tag", t)
	}
	c := r.command(ctx, append(args, "--", path)...)
	var errb bytes.Buffer
	c.Stderr = &errb
	c.Env = append(c.Env, "RESTIC_PROGRESS_FPS=4")
	out, err := c.StdoutPipe()
	if err != nil {
		return 0, err
	}
	if err := c.Start(); err != nil {
		return 0, err
	}
	var added int64
	sc := bufio.NewScanner(out)
	sc.Buffer(nil, 1<<20)
	for sc.Scan() {
		var m struct {
			Type    string  `json:"message_type"`
			Percent float64 `json:"percent_done"`
			Added   int64   `json:"data_added_packed"`
		}
		if json.Unmarshal(sc.Bytes(), &m) != nil {
			continue
		}
		switch m.Type {
		case "status":
			progress(min(m.Percent, 1))
		case "summary":
			added = m.Added
		}
	}
	_, _ = io.Copy(io.Discard, out)
	return added, explain(c.Wait(), errb.String())
}

// Dump writes a stored file to w.
func (r *Repo) Dump(ctx context.Context, id, path string, w io.Writer) error {
	if !ValidID(id) {
		return errors.New("bad version id")
	}
	return r.run(ctx, w, "dump", "--no-lock", "--", id, path)
}
