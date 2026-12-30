package backup

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"maps"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/murilopereirame/secure-save/internal/auth"
	"github.com/murilopereirame/secure-save/internal/rclone"
	"github.com/murilopereirame/secure-save/internal/restic"
	"github.com/murilopereirame/secure-save/internal/store"
)

const (
	servePort  = "8081"
	movePort   = "8082"
	serveUser  = "secure-save"
	keepRuns   = 100
	lookEvery  = 30 * time.Second
	namesEvery = 10 * time.Minute
	coverAgain = time.Hour // when to ask a console again for a cover it did not have
	retryAfter = 5 * time.Minute
)

// coversFor is how long a console may take to give covers before the online lookup gets its turn.
var coversFor = time.Minute

var (
	ErrBusy          = errors.New("something else is running, try again when it is done")
	ErrNoStorage     = errors.New("connect a storage provider first")
	ErrNeedsPassword = errors.New("there is already a backup in that folder: enter its encryption password to use it")
	ErrNotEmpty      = errors.New("that folder already has other files in it: choose an empty one")
	ErrNoVersion     = errors.New("that version does not exist")
	ErrNoRestore     = errors.New("this console fetches its own saves: download the version, or restore it from the console")

	remotePattern = regexp.MustCompile(`^r[0-9a-f]{12}$`)
)

// Config is what a Service needs.
type Config struct {
	Store     *store.Store
	Rclone    *rclone.Client
	ServeHost string // rclone's host name, as restic reaches it
	ResticBin string
	DataDir   string
	Sources   []Source
	Catalogs  []Catalog
}

// Service stores versions and brings them back.
type Service struct {
	Config
	inbox *Inbox
	named chan struct{} // poked when there may be games without a name
	kick  chan struct{}
	op    sync.Mutex // held by whatever writes to the repository

	mu       sync.Mutex
	status   Status
	versions []Version
	loaded   bool
	offers   map[string][]Offer // what each source had when last asked
	manual   bool
	retryAt  time.Time
}

// Step is one save of the run in progress.
type Step struct {
	Save
	PlatformName string `json:"platform_name"`
	State        string `json:"state"` // waiting, uploading or done
}

// Status is what is going on now.
type Status struct {
	Phase   string    `json:"phase"` // idle, collecting, uploading, moving or restoring
	Percent int       `json:"percent"`
	Queue   []Step    `json:"queue"`
	Target  string    `json:"target,omitempty"`
	Error   string    `json:"error,omitempty"`
	LastRun time.Time `json:"last_run,omitzero"`
}

// New makes a Service. Call Run to start it.
func New(c Config) (*Service, error) {
	in, err := OpenInbox(c.DataDir)
	if err != nil {
		return nil, err
	}
	for _, d := range []string{"cache", "covers/online"} {
		if err := os.MkdirAll(filepath.Join(c.DataDir, d), 0o700); err != nil {
			return nil, err
		}
	}
	return &Service{Config: c, inbox: in, kick: make(chan struct{}, 1), named: make(chan struct{}, 1), status: Status{Phase: "idle"}}, nil
}

// Run looks for new saves until ctx ends.
func (s *Service) Run(ctx context.Context) {
	s.forgetUnusedRemotes(ctx)
	go s.keepNames(ctx)
	t := time.NewTicker(lookEvery)
	defer t.Stop()
	for {
		s.look(ctx)
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		case <-s.kick:
		}
	}
}

func poke(c chan struct{}) {
	select {
	case c <- struct{}{}:
	default:
	}
}

// BackupNow asks every source for changed saves and stores what is new.
func (s *Service) BackupNow() error {
	if s.Store.Get().Remote == nil {
		return ErrNoStorage
	}
	s.mu.Lock()
	busy := s.status.Phase != "idle"
	if !busy {
		s.manual, s.retryAt = true, time.Time{}
	}
	s.mu.Unlock()
	if busy {
		return ErrBusy
	}
	poke(s.kick)
	return nil
}

// Status reports what is going on.
func (s *Service) Status() Status {
	s.mu.Lock()
	defer s.mu.Unlock()
	st := s.status
	st.Queue = slices.Clone(st.Queue)
	return st
}

func (s *Service) set(fn func(*Status)) {
	s.mu.Lock()
	defer s.mu.Unlock()
	fn(&s.status)
}

func (s *Service) idle() {
	s.set(func(st *Status) { st.Phase, st.Percent, st.Queue, st.Target = "idle", 0, nil, "" })
}

// Receive takes a save from a device. It returns false when the newest version is the same.
func (s *Service) Receive(save Save, content io.Reader) (bool, error) {
	save.Saved = clampSaved(save.Saved, time.Now()).UTC().Truncate(time.Second)
	if err := save.Validate(); err != nil {
		return false, err
	}
	added, err := s.inbox.receive(save, content, func(sha string) bool { return s.newest(save) != sha })
	if added {
		poke(s.kick)
	}
	return added, err
}

// newest is the hash of the last save received like this one, stored or still waiting.
func (s *Service) newest(save Save) string {
	var sha string
	var at time.Time
	see := func(o Save) {
		if o.key() == save.key() && !o.Saved.Before(at) {
			sha, at = o.SHA256, o.Saved
		}
	}
	for _, v := range s.known() {
		see(v.Save)
	}
	waiting, _ := s.inbox.pending()
	for _, w := range waiting {
		see(w.Save)
	}
	return sha
}

func (s *Service) known() []Version {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.versions
}

// ask has a source say what it has now.
func (s *Service) ask(ctx context.Context, src Source, now bool) error {
	info := src.Info()
	offers, err := src.Offers(ctx, now)
	if err != nil {
		return fmt.Errorf("%s: %w", info.Name, err)
	}
	mine := make([]Offer, 0, len(offers)) // the source may keep its own list
	for _, o := range offers {
		o.Save = o.named(info)
		if err := o.Validate(); err != nil {
			slog.Warn("skipped a save that can't be stored", "source", info.ID, "file", o.File, "error", err)
			continue
		}
		mine = append(mine, o)
	}
	s.mu.Lock()
	if s.offers == nil {
		s.offers = map[string][]Offer{}
	}
	s.offers[info.ID] = mine
	s.mu.Unlock()
	return nil
}

// fetch downloads what a source has that is new, and wanted.
func (s *Service) fetch(ctx context.Context, src Source, wanted func(Offer) bool) error {
	have, _, err := s.have()
	if err != nil {
		return err
	}
	info := src.Info()
	s.mu.Lock()
	offers := s.offers[info.ID]
	s.mu.Unlock()
	var problems []error
	for _, o := range offers {
		if have[o.key()] || !wanted(o) {
			continue
		}
		s.set(func(st *Status) { st.Phase = "collecting" })
		if err := s.download(ctx, o); err != nil {
			problems = append(problems, fmt.Errorf("%s: %s could not be downloaded: %w", info.Name, o.Game, err))
		}
	}
	return errors.Join(problems...)
}

// chosen reports whether an offer is part of the backup.
func chosen(o Offer) bool { return !o.Skip }

func (o Offer) named(info Info) Save {
	save := o.Save
	save.Source, save.Platform = info.ID, info.Platform
	save.Saved = clampSaved(save.Saved, time.Now()).UTC().Truncate(time.Second)
	return save
}

// download puts an offer in the inbox.
func (s *Service) download(ctx context.Context, o Offer) error {
	content, err := o.Open(ctx)
	if err != nil {
		return err
	}
	defer content.Close()
	_, err = s.inbox.receive(o.Save, content, func(string) bool { return true })
	return err
}

// have tells which saves are stored or in the inbox, and lists the inbox.
func (s *Service) have() (map[string]bool, []Item, error) {
	items, err := s.inbox.pending()
	have := map[string]bool{}
	for _, v := range s.known() {
		have[v.key()] = true
	}
	for _, it := range items {
		have[it.key()] = true
	}
	return have, items, err
}

// waiting lists what is not stored yet, oldest first: the inbox, and what the sources last had.
func (s *Service) waiting(wanted func(Offer) bool) ([]Item, error) {
	have, items, err := s.have()
	if err != nil {
		return nil, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, offers := range s.offers {
		for _, o := range offers {
			if !have[o.key()] && wanted(o) {
				items = append(items, Item{Save: o.Save, Size: o.Size})
			}
		}
	}
	slices.SortStableFunc(items, func(a, b Item) int { return a.Saved.Compare(b.Saved) })
	return items, nil
}

// ready lists what can be stored now.
func (s *Service) ready() ([]Item, error) {
	items, err := s.inbox.pending()
	slices.SortStableFunc(items, func(a, b Item) int { return a.Saved.Compare(b.Saved) })
	return items, err
}

func (s *Service) look(ctx context.Context) {
	remote := s.Store.Get().Remote
	if remote == nil {
		return
	}
	s.mu.Lock()
	manual, wait := s.manual, time.Now().Before(s.retryAt)
	s.manual = false
	s.mu.Unlock()
	if wait || !s.op.TryLock() {
		return
	}
	defer s.op.Unlock()

	run := store.Run{Started: time.Now().UTC()}
	var problems []string
	defer s.idle()
	if manual {
		s.set(func(st *Status) { st.Phase = "collecting" })
	}
	err := s.load(ctx, *remote)
	var items []Item
	if err == nil {
		// A source that fails does not hold up the others.
		for _, src := range s.Sources {
			perr := s.ask(ctx, src, manual)
			if perr == nil {
				perr = s.fetch(ctx, src, chosen)
			}
			if perr != nil {
				problems = append(problems, strings.ReplaceAll(perr.Error(), "\n", "; "))
			}
		}
		items, err = s.ready()
	}
	if err == nil && len(items) > 0 {
		run.Saves, run.Uploaded, err = s.upload(ctx, *remote, items)
		poke(s.named)
	}
	if ctx.Err() != nil {
		return
	}
	if err != nil {
		slog.Error("backup failed", "error", err)
		problems = append(problems, err.Error())
	}
	run.Error = strings.Join(problems, "; ")
	s.mu.Lock()
	repeated := run.Error != "" && run.Error == s.status.Error
	s.status.Error = run.Error
	if err != nil {
		s.retryAt = time.Now().Add(retryAfter)
	} else {
		s.status.LastRun = run.Started
	}
	s.mu.Unlock()
	if manual || len(items) > 0 || (run.Error != "" && !repeated) {
		run.Seconds = int(time.Since(run.Started).Seconds())
		s.record(run)
	}
}

func (s *Service) record(run store.Run) {
	err := s.Store.Update(func(st *store.State) error {
		st.Runs = append([]store.Run{run}, st.Runs...)
		st.Runs = st.Runs[:min(len(st.Runs), keepRuns)]
		return nil
	})
	if err != nil {
		slog.Error("could not save the activity", "error", err)
	}
}

func (s *Service) upload(ctx context.Context, remote store.Remote, items []Item) (saves int, uploaded int64, err error) {
	repo, err := s.repo(ctx, remote, servePort)
	if err != nil {
		return 0, 0, err
	}
	var total, done int64
	steps := make([]Step, len(items))
	platforms := s.Store.Get().Platforms
	for i, it := range items {
		total += it.Size
		steps[i] = Step{Save: it.Save, PlatformName: PlatformName(platforms, it.Platform), State: "waiting"}
	}
	s.set(func(st *Status) { st.Phase, st.Percent, st.Queue = "uploading", 0, steps })
	defer func() {
		// Even after a failure, what was stored must show.
		if saves > 0 {
			if lerr := s.reload(ctx, repo); err == nil {
				err = lerr
			}
		}
	}()
	for i, it := range items {
		s.set(func(st *Status) { st.Queue[i].State = "uploading" })
		n, err := repo.Backup(ctx, it.Path, it.tags(), func(f float64) {
			if total > 0 {
				s.set(func(st *Status) { st.Percent = int(100 * (float64(done) + f*float64(it.Size)) / float64(total)) })
			}
		})
		if err != nil {
			return saves, uploaded, err
		}
		if it.done != nil {
			it.done()
		}
		saves++
		uploaded += n
		done += it.Size
		s.set(func(st *Status) { st.Queue[i].State = "done" })
	}
	return saves, uploaded, nil
}

// repo makes sure rclone serves the remote and returns the repository on it.
func (s *Service) repo(ctx context.Context, remote store.Remote, port string) (*restic.Repo, error) {
	key, err := s.secret(func(st *store.State) *string { return &st.ResticKey }, 20)
	if err != nil {
		return nil, err
	}
	pass, err := s.secret(func(st *store.State) *string { return &st.ServePassword }, 24)
	if err != nil {
		return nil, err
	}
	if err := s.Rclone.Serve(ctx, remote.Fs(), ":"+port, serveUser, pass); err != nil {
		return nil, err
	}
	return &restic.Repo{
		Bin: s.ResticBin, URL: "rest:http://" + s.ServeHost + ":" + port + "/", User: serveUser, Pass: pass, Password: key,
		CacheDir: filepath.Join(s.DataDir, "cache"), TmpDir: filepath.Join(s.DataDir, "tmp"),
	}, nil
}

// secret reads a sealed secret, making one of n random bytes the first time.
func (s *Service) secret(field func(*store.State) *string, n int) (string, error) {
	st := s.Store.Get()
	if v := *field(&st); v != "" {
		return s.Store.Unseal(v)
	}
	plain := auth.Token(n)
	return plain, s.setSecret(field, plain)
}

func (s *Service) setSecret(field func(*store.State) *string, plain string) error {
	return s.Store.Update(func(st *store.State) error {
		*field(st) = s.Store.Seal(plain)
		return nil
	})
}

// load reads the versions once; later changes keep them up to date.
func (s *Service) load(ctx context.Context, remote store.Remote) error {
	s.mu.Lock()
	loaded := s.loaded
	s.mu.Unlock()
	if loaded {
		return nil
	}
	repo, err := s.repo(ctx, remote, servePort)
	if err != nil {
		return err
	}
	// This app is the only writer, so a lock found now is from a run that was cut off.
	if err := repo.Unlock(ctx); err != nil {
		return err
	}
	return s.reload(ctx, repo)
}

func (s *Service) reload(ctx context.Context, repo *restic.Repo) error {
	snaps, err := repo.Snapshots(ctx)
	if err != nil {
		return err
	}
	var vs []Version
	for _, sn := range snaps {
		if v, ok := version(sn); ok {
			vs = append(vs, v)
		}
	}
	newestFirst(vs)
	s.mu.Lock()
	s.versions, s.loaded = vs, true
	s.mu.Unlock()
	return nil
}

// Game is a game with at least one save.
type Game struct {
	Platform     string    `json:"platform"`
	PlatformName string    `json:"platform_name"`
	ID           string    `json:"id"`
	Name         string    `json:"name"`
	Versions     int       `json:"versions"`
	Saved        time.Time `json:"saved"`
	Status       string    `json:"status"` // stored, waiting or uploading
	Cover        bool      `json:"cover"`

	named    bool // has a name, not just an id
	ownCover bool // the cover came from the console
}

// Games lists every game, the one saved last first.
func (s *Service) Games() ([]Game, error) {
	st := s.Store.Get()
	games := map[string]*Game{}
	get := func(sv Save) *Game {
		g := games[sv.GameKey()]
		if g == nil {
			g = &Game{Platform: sv.Platform, PlatformName: PlatformName(st.Platforms, sv.Platform), ID: sv.Game, Name: st.Games[sv.GameKey()], Status: "stored"}
			g.named = g.Name != ""
			if !g.named {
				g.Name = sv.Game
			}
			g.ownCover = exists(s.coverPath(sv.Platform, sv.Game))
			g.Cover = g.ownCover || exists(s.foundCoverPath(sv.Platform, sv.Game))
			games[sv.GameKey()] = g
		}
		if sv.Saved.After(g.Saved) {
			g.Saved = sv.Saved
		}
		return g
	}
	for _, v := range s.known() {
		get(v.Save).Versions++
	}
	waiting, err := s.waiting(chosen)
	if err != nil {
		return nil, err
	}
	for _, w := range waiting {
		get(w.Save).Status = "waiting"
	}
	for _, q := range s.Status().Queue {
		if q.State == "uploading" {
			get(q.Save).Status = "uploading"
		}
	}
	list := make([]Game, 0, len(games))
	for _, g := range games {
		list = append(list, *g)
	}
	slices.SortFunc(list, func(a, b Game) int {
		if c := b.Saved.Compare(a.Saved); c != 0 {
			return c
		}
		return strings.Compare(a.Platform+a.ID, b.Platform+b.ID)
	})
	return list, nil
}

func exists(file string) bool {
	_, err := os.Stat(file)
	return err == nil
}

// Versions lists stored versions, newest first. Empty arguments match everything.
func (s *Service) Versions(platform, game, profile string) []Version {
	out := []Version{}
	for _, v := range s.known() {
		if (platform == "" || v.Platform == platform) && (game == "" || v.Game == game) && (profile == "" || v.Profile == profile) {
			out = append(out, v)
		}
	}
	return out
}

// Version finds one version.
func (s *Service) Version(id string) (Version, error) {
	for _, v := range s.known() {
		if v.ID == id {
			return v, nil
		}
	}
	return Version{}, ErrNoVersion
}

// Content writes a version's file to w.
func (s *Service) Content(ctx context.Context, v Version, w io.Writer) error {
	remote := s.Store.Get().Remote
	if remote == nil {
		return ErrNoStorage
	}
	repo, err := s.repo(ctx, *remote, servePort)
	if err != nil {
		return err
	}
	return repo.Dump(ctx, v.ID, v.path, w)
}

func (s *Service) restorer(source string) (Source, Restorer) {
	for _, src := range s.Sources {
		if r, ok := src.(Restorer); ok && src.Info().ID == source {
			return src, r
		}
	}
	return nil, nil
}

// CanRestore reports whether a version can be put back from here.
func (s *Service) CanRestore(v Version) bool {
	_, r := s.restorer(v.Source)
	return r != nil
}

// Restore stores the save that is on the console now, and then puts a version in its place.
func (s *Service) Restore(ctx context.Context, id string) error {
	v, err := s.Version(id)
	if err != nil {
		return err
	}
	src, r := s.restorer(v.Source)
	if r == nil {
		return ErrNoRestore
	}
	if !s.op.TryLock() {
		return ErrBusy
	}
	defer s.op.Unlock()
	s.set(func(st *Status) { st.Phase = "restoring" })
	defer s.idle()
	if err := s.keepCurrent(ctx, src, v); err != nil {
		return fmt.Errorf("nothing was restored, because the current save could not be backed up first: %w", err)
	}
	s.set(func(st *Status) { st.Phase, st.Queue = "restoring", nil })
	return r.Restore(ctx, v, func(w io.Writer) error { return s.Content(ctx, v, w) })
}

func (s *Service) keepCurrent(ctx context.Context, src Source, v Version) error {
	remote := s.Store.Get().Remote
	if remote == nil {
		return ErrNoStorage
	}
	if err := s.ask(ctx, src, true); err != nil {
		return err
	}
	mine := func(o Save) bool { return o.Platform == v.Platform && o.Game == v.Game && o.Profile == v.Profile }
	wanted := func(o Offer) bool { return chosen(o) || mine(o.Save) }
	fetched := s.fetch(ctx, src, wanted)
	items, err := s.ready()
	if err != nil {
		return err
	}
	if len(items) > 0 {
		if _, _, err := s.upload(ctx, *remote, items); err != nil {
			return err
		}
	}
	// Another game's trouble does not matter here.
	left, err := s.waiting(wanted)
	if err != nil {
		return err
	}
	if slices.ContainsFunc(left, func(it Item) bool { return mine(it.Save) }) {
		return cmp.Or(fetched, errors.New("it changed meanwhile, try again"))
	}
	return nil
}

// CleanPath tidies a folder on a storage provider.
func CleanPath(p string) (string, error) {
	p = strings.Trim(strings.TrimSpace(p), "/")
	if p == "" {
		return "", errors.New("enter a folder")
	}
	if len(p) > 200 || strings.ContainsAny(p, ":\\\x00\n\r") || slices.Contains(strings.Split(p, "/"), "..") {
		return "", errors.New("that folder name can't be used")
	}
	if p = path.Clean(p); p == "." {
		return "", errors.New("enter a folder")
	}
	return p, nil
}

// NewRemoteName makes a name for a remote being set up.
func NewRemoteName() string { return "r" + auth.Token(6) }

// ValidRemoteName reports whether NewRemoteName could have made name.
func ValidRemoteName(name string) bool { return remotePattern.MatchString(name) }

// Connect starts using a remote that rclone already knows. With a remote in use, everything is
// moved to the new one in the background; otherwise it is ready when Connect returns.
func (s *Service) Connect(ctx context.Context, remote store.Remote, password string) error {
	if !s.op.TryLock() {
		return ErrBusy
	}
	old := s.Store.Get().Remote
	if old != nil && old.Name == remote.Name {
		s.op.Unlock()
		return errors.New("that storage is already in use")
	}
	if err := s.Rclone.Mkdir(ctx, remote.Fs()); err != nil {
		s.op.Unlock()
		return err
	}
	if old == nil {
		defer s.op.Unlock()
		return s.first(ctx, remote, password)
	}
	if err := s.canMoveTo(ctx, remote); err != nil {
		s.op.Unlock()
		return err
	}
	s.set(func(st *Status) { st.Phase, st.Percent, st.Target = "moving", 0, remote.Provider })
	go func() {
		defer s.op.Unlock()
		defer s.idle()
		run := store.Run{Started: time.Now().UTC()}
		if err := s.move(context.WithoutCancel(ctx), *old, remote); err != nil {
			slog.Error("move failed", "error", err)
			run.Error = "Moving to " + remote.Provider + " failed: " + err.Error()
			run.Seconds = int(time.Since(run.Started).Seconds())
			s.record(run)
		}
		s.set(func(st *Status) { st.Error = run.Error })
	}()
	return nil
}

func (s *Service) first(ctx context.Context, remote store.Remote, password string) (err error) {
	defer func() {
		if err != nil {
			// Don't let a wrong guess become the password of a later, new backup.
			_ = s.Store.Update(func(st *store.State) error { st.ResticKey = ""; return nil })
		}
	}()
	if password = strings.TrimSpace(password); password != "" {
		if err := s.setSecret(func(st *store.State) *string { return &st.ResticKey }, password); err != nil {
			return err
		}
	}
	repo, err := s.repo(ctx, remote, servePort)
	if err != nil {
		return err
	}
	switch err := repo.Exists(ctx); {
	case errors.Is(err, restic.ErrWrongPassword) && password == "":
		return ErrNeedsPassword
	case errors.Is(err, restic.ErrNoRepo):
		files, lerr := s.Rclone.List(ctx, remote.Fs())
		if lerr != nil {
			return lerr
		}
		if len(files) > 0 {
			return ErrNotEmpty
		}
		if err := repo.Init(ctx); err != nil {
			return err
		}
	case err != nil:
		return err
	}
	if err := s.reload(ctx, repo); err != nil {
		return err
	}
	if err := s.Store.Update(func(st *store.State) error { st.Remote = &remote; return nil }); err != nil {
		return err
	}
	s.mu.Lock()
	s.retryAt, s.status.Error = time.Time{}, ""
	s.mu.Unlock()
	poke(s.kick)
	return nil
}

// canMoveTo allows an empty folder, or one a move of this same backup was cut off in.
func (s *Service) canMoveTo(ctx context.Context, remote store.Remote) error {
	files, err := s.Rclone.List(ctx, remote.Fs())
	if err != nil || len(files) == 0 {
		return err
	}
	for _, f := range files {
		if !slices.Contains([]string{"config", "data", "index", "keys", "locks", "snapshots"}, f) {
			return ErrNotEmpty
		}
	}
	if !slices.Contains(files, "config") {
		return nil
	}
	repo, err := s.repo(ctx, remote, movePort)
	if err != nil {
		return err
	}
	if err := repo.Exists(ctx); err != nil {
		return ErrNotEmpty
	}
	return nil
}

func (s *Service) move(ctx context.Context, from, to store.Remote) error {
	err := s.Rclone.Copy(ctx, from.Fs(), to.Fs(), func(f float64) {
		s.set(func(st *Status) { st.Percent = int(100 * f) })
	})
	if err != nil {
		return err
	}
	repo, err := s.repo(ctx, to, movePort)
	if err != nil {
		return err
	}
	if err := repo.Check(ctx); err != nil {
		return fmt.Errorf("the copy did not pass its check: %w", err)
	}
	if err := s.reload(ctx, repo); err != nil {
		return err
	}
	if err := s.Store.Update(func(st *store.State) error { st.Remote = &to; return nil }); err != nil {
		return err
	}
	// The old login is no longer needed. The files there stay.
	if err := s.Rclone.Delete(ctx, from.Name); err != nil {
		slog.Warn("could not forget the old storage login", "error", err)
	}
	poke(s.kick)
	return nil
}

// forgetUnusedRemotes drops logins left by a setup that was not finished.
func (s *Service) forgetUnusedRemotes(ctx context.Context) {
	names, err := s.Rclone.Remotes(ctx)
	if err != nil {
		return
	}
	used := s.Store.Get().Remote
	for _, n := range names {
		if ValidRemoteName(n) && (used == nil || used.Name != n) {
			_ = s.Rclone.Delete(ctx, n)
		}
	}
}

// Test proves the storage can be reached and the backup on it opened.
func (s *Service) Test(ctx context.Context) error {
	remote := s.Store.Get().Remote
	if remote == nil {
		return ErrNoStorage
	}
	repo, err := s.repo(ctx, *remote, servePort)
	if err != nil {
		return err
	}
	return repo.Exists(ctx)
}

// EncryptionPassword is what opens the backups without this app.
func (s *Service) EncryptionPassword() (string, error) {
	st := s.Store.Get()
	if st.ResticKey == "" || st.Remote == nil {
		return "", ErrNoStorage
	}
	return s.Store.Unseal(st.ResticKey)
}

// SetName remembers what a game is called.
func (s *Service) SetName(platform, game, name string) error {
	name = cleanName(name)
	key := Save{Platform: platform, Game: game}.GameKey()
	if name == "" || s.Store.Get().Games[key] == name {
		return nil
	}
	return s.setNames(map[string]string{key: name})
}

func cleanName(name string) string {
	name = strings.TrimSpace(strings.ToValidUTF8(name, ""))
	if r := []rune(name); len(r) > 120 {
		name = string(r[:120])
	}
	return name
}

func (s *Service) setNames(names map[string]string) error {
	return s.Store.Update(func(st *store.State) error {
		if st.Games == nil {
			st.Games = map[string]string{}
		}
		maps.Copy(st.Games, names)
		return nil
	})
}

func (s *Service) coverPath(platform, game string) string {
	return filepath.Join(s.DataDir, "covers", platform+"_"+game)
}

// Cover returns a game's picture and its type.
func (s *Service) Cover(platform, game string) ([]byte, string, error) {
	if !ValidPlatform(platform) || !ValidGame(game) {
		return nil, "", os.ErrNotExist
	}
	b, err := os.ReadFile(s.coverPath(platform, game))
	if errors.Is(err, os.ErrNotExist) {
		b, err = os.ReadFile(s.foundCoverPath(platform, game))
	}
	return b, http.DetectContentType(b), err
}

func isPicture(b []byte) bool {
	return slices.Contains([]string{"image/png", "image/jpeg", "image/webp"}, http.DetectContentType(b))
}

// SetCover keeps a picture of a game.
func (s *Service) SetCover(platform, game string, picture []byte) error {
	if !ValidPlatform(platform) || !ValidGame(game) {
		return errors.New("bad game id")
	}
	if !isPicture(picture) {
		return errors.New("a cover must be a PNG, JPEG or WebP picture")
	}
	return os.WriteFile(s.coverPath(platform, game), picture, 0o600)
}

func (s *Service) keepNames(ctx context.Context) {
	t := time.NewTicker(time.Minute)
	defer t.Stop()
	last, next, asked := map[string]time.Time{}, map[string]time.Time{}, map[string]time.Time{}
	for {
		for _, src := range s.Sources {
			id := src.Info().ID
			if lib, ok := src.(Library); ok && time.Since(last[id]) > namesEvery && s.learn(ctx, src.Info().Platform, lib, asked) == nil {
				last[id] = time.Now()
			}
		}
		s.lookUp(ctx, next) // after the consoles, which know best
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		case <-s.named:
			clear(last)
		}
	}
}

func (s *Service) learnProfiles(ctx context.Context, platform string, p Profiled) error {
	all, err := p.Profiles(ctx, nil)
	if err != nil {
		return err
	}
	now := s.Store.Get().Profiles
	if !slices.ContainsFunc(all, func(p Profile) bool { return p.Name != "" && now[platform+"/"+p.ID] != p.Name }) {
		return nil
	}
	return s.Store.Update(func(st *store.State) error {
		names := maps.Clone(st.Profiles)
		if names == nil {
			names = map[string]string{}
		}
		for _, p := range all {
			if p.Name != "" {
				names[platform+"/"+p.ID] = p.Name
			}
		}
		st.Profiles = names
		return nil
	})
}

// ProfileName is what the owner of a save is called on the console, if that is known.
func (s *Service) ProfileName(v Version) string {
	return s.Store.Get().Profiles[v.Platform+"/"+v.Profile]
}

// learn asks a library for names and for the covers of games that have saves. asked holds when it
// had no cover for a game. Each can take a while, so what is left is done the next time.
func (s *Service) learn(ctx context.Context, platform string, lib Library, asked map[string]time.Time) error {
	names, err := lib.Names(ctx)
	if err != nil {
		return err
	}
	if p, ok := lib.(Profiled); ok {
		if err := s.learnProfiles(ctx, platform, p); err != nil {
			slog.Warn("could not learn the names of the profiles", "error", err)
		}
	}
	keyed := map[string]string{}
	for id, n := range names {
		if ValidGame(id) {
			keyed[Save{Platform: platform, Game: id}.GameKey()] = n
		}
	}
	if err := s.setNames(keyed); err != nil {
		return err
	}
	games, err := s.Games()
	if err != nil {
		return err
	}
	if len(games) == 0 {
		return errors.New("nothing to learn yet")
	}
	ctx, cancel := context.WithTimeout(ctx, coversFor)
	defer cancel()
	for _, g := range games {
		key := Save{Platform: g.Platform, Game: g.ID}.GameKey()
		if g.Platform != platform || g.ownCover || time.Since(asked[key]) < coverAgain {
			continue
		}
		b, err := lib.Cover(ctx, g.ID)
		if ctx.Err() != nil {
			asked[key] = time.Now() // so that one slow game does not hold up the others for ever
			return errors.New("the console was too slow to give every cover")
		}
		if err != nil || s.SetCover(g.Platform, g.ID, b) != nil {
			asked[key] = time.Now()
		}
	}
	return nil
}
