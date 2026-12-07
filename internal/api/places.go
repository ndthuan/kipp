package api

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/ndthuan/kipp/internal/auth"
	"github.com/ndthuan/kipp/internal/config"
	"github.com/ndthuan/kipp/internal/enginepool"
	"github.com/ndthuan/kipp/internal/runnerhub"
	"github.com/ndthuan/kipp/internal/store"
)

// RunnerInfo is what an admin sees of a standing runner: its record and,
// once it has connected, what the server sees of it now. Never its token.
type RunnerInfo struct {
	Name       string
	Labels     []string
	Executors  int
	Weight     int
	Enabled    bool
	Online     bool
	Since      time.Time
	Version    string
	OS, Arch   string
	Stages     []string
	Running    []runnerhub.StageRef
	Busy       int
	LastSeenAt *time.Time
}

// BuiltInInfo is what an admin sees of the built-in runner, the server's
// own executors.
type BuiltInInfo struct {
	Executors, Busy int
	RunsStages      bool
	Stages          []string
}

// BuiltIn is the built-in runner as it is now, for an admin.
func (s *Service) BuiltIn(ctx context.Context, u *store.User) (*BuiltInInfo, error) {
	if !u.Admin {
		return nil, ErrForbidden
	}
	q, err := s.deps.Dispatch.Queue(ctx)
	if err != nil {
		return nil, err
	}
	info := &BuiltInInfo{Executors: q.Executors, Busy: q.Busy, RunsStages: q.RunsStages, Stages: []string{}}
	for _, r := range q.Running {
		for _, st := range r.Stages {
			_, waits := r.Waiting[st]
			_, away := r.Remote[st]
			if !waits && !away {
				info.Stages = append(info.Stages, fmt.Sprintf("%s#%d/%s", r.Build.Job, r.Build.Number, st))
			}
		}
	}
	return info, nil
}

// Engines are the Docker engines by name, for an admin; a token may read
// them. Each is its record, and what the server sees of it now once it
// has read it.
func (s *Service) Engines(ctx context.Context, u *store.User) ([]enginepool.EngineStatus, error) {
	if !u.Admin {
		return nil, ErrForbidden
	}
	rows, err := s.deps.Store.Engines(ctx)
	if err != nil {
		return nil, err
	}
	live := map[string]enginepool.EngineStatus{}
	if s.deps.Engines != nil {
		for _, e := range s.deps.Engines() {
			live[e.Name] = e
		}
	}
	out := make([]enginepool.EngineStatus, 0, len(rows))
	for _, e := range rows {
		st := live[e.Name]
		st.Name, st.Kind, st.URL, st.Labels, st.Max, st.Enabled = e.Name, e.Kind, enginepool.Redact(e.URL), e.Labels, e.Max, e.Enabled
		if st.Running == nil {
			st.Running = []string{}
		}
		out = append(out, st)
	}
	return out, nil
}

// Runners are the standing runners by name, for an admin; a token may read
// them.
func (s *Service) Runners(ctx context.Context, u *store.User) ([]RunnerInfo, error) {
	if !u.Admin {
		return nil, ErrForbidden
	}
	rows, err := s.deps.Store.Runners(ctx)
	if err != nil {
		return nil, err
	}
	live := map[string]runnerhub.Status{}
	if s.deps.Runners != nil {
		for _, a := range s.deps.Runners() {
			if a.Build == 0 {
				live[a.Name] = a
			}
		}
	}
	out := make([]RunnerInfo, 0, len(rows))
	for _, a := range rows {
		info := RunnerInfo{Name: a.Name, Labels: a.Labels, Executors: a.Executors, Weight: a.Weight, Enabled: a.Enabled,
			Version: a.Version, OS: a.OS, Arch: a.Arch, LastSeenAt: a.LastSeenAt, Stages: []string{}}
		if l, ok := live[a.Name]; ok {
			info.Online, info.Since, info.Stages = l.Online, l.Since, append(info.Stages, l.Stages...)
			info.Running, info.Busy = l.Running, l.Busy
			if l.Version != "" {
				info.Version, info.OS, info.Arch = l.Version, l.OS, l.Arch
			}
		}
		out = append(out, info)
	}
	return out, nil
}

func (s *Service) placesChanged(ctx context.Context) {
	if s.deps.PlacesChanged != nil {
		s.deps.PlacesChanged(ctx)
	}
}

// AddEngine registers an engine. Its URL is checked, never dialled: an
// engine that is asleep is one a stage waits for, not a mistake.
func (s *Service) AddEngine(ctx context.Context, u *store.User, sess *store.Session, e store.Engine) error {
	if err := administers(u, sess); err != nil {
		return err
	}
	e.Kind, e.Enabled = "docker", true
	if err := enginepool.Check(&e); err != nil {
		return fmt.Errorf("%w: %w", ErrBadInput, err)
	}
	var open enginepool.Opener
	if s.deps.Open != nil {
		open = enginepool.StoreOpener(s.deps.Store, s.deps.Open)
	}
	if err := enginepool.CheckSecrets(ctx, &e, open); err != nil {
		return fmt.Errorf("%w: %w", ErrBadInput, err)
	}
	if err := s.deps.Store.AddEngine(ctx, e); errors.Is(err, store.ErrNameTaken) {
		return fmt.Errorf("%w: an engine called %s is there already", ErrConflict, e.Name)
	} else if err != nil {
		return err
	}
	s.record(ctx, u.Name, "engine.add", e.Name, EngineDetail(&e))
	s.placesChanged(ctx)
	return nil
}

// EngineEdit is a change to an engine; a field left nil stays as it is.
type EngineEdit struct {
	Labels  []string
	Max     *int
	Enabled *bool
}

// SetEngine changes an engine's labels, its limit or whether it is
// enabled, in effect at once: a disabled one takes no new container, and
// what runs past a lowered limit finishes.
func (s *Service) SetEngine(ctx context.Context, u *store.User, sess *store.Session, name string, ed EngineEdit) error {
	if err := administersHere(u, sess); err != nil {
		return err
	}
	e, err := editedEngine(ctx, s.deps.Store, name, ed)
	if err != nil {
		return err
	}
	if err := keepEngine(ctx, s.deps.Store, e); err != nil {
		return err
	}
	s.record(ctx, u.Name, "engine.set", name, EngineDetail(e))
	s.placesChanged(ctx)
	return nil
}

func editedEngine(ctx context.Context, st *store.Store, name string, ed EngineEdit) (*store.Engine, error) {
	e, err := st.Engine(ctx, name)
	if err != nil {
		return nil, missing(err)
	}
	if ed.Labels != nil {
		e.Labels = ed.Labels
	}
	if ed.Max != nil {
		e.Max = *ed.Max
	}
	if ed.Enabled != nil {
		e.Enabled = *ed.Enabled
	}
	if err := enginepool.Check(e); err != nil {
		return nil, fmt.Errorf("%w: %w", ErrBadInput, err)
	}
	return e, nil
}

func keepEngine(ctx context.Context, st *store.Store, e *store.Engine) error {
	return missing(st.UpdateEngine(ctx, *e))
}

// SetEngineEnabled enables an engine or disables it.
func (s *Service) SetEngineEnabled(ctx context.Context, u *store.User, sess *store.Session, name string, on bool) error {
	return s.SetEngine(ctx, u, sess, name, EngineEdit{Enabled: &on})
}

// DeleteEngine removes an engine; the containers it runs finish.
func (s *Service) DeleteEngine(ctx context.Context, u *store.User, sess *store.Session, name string) error {
	if err := administersHere(u, sess); err != nil {
		return err
	}
	if err := s.deps.Store.DeleteEngine(ctx, name); err != nil {
		return missing(err)
	}
	s.record(ctx, u.Name, "engine.rm", name, "")
	s.placesChanged(ctx)
	return nil
}

// AddRunner registers a standing runner and returns its token, the one time
// it is seen.
func (s *Service) AddRunner(ctx context.Context, u *store.User, sess *store.Session, name string, labels []string, executors int) (string, error) {
	if err := administers(u, sess); err != nil {
		return "", err
	}
	if err := runnerhub.CheckRunner(name, labels, executors); err != nil {
		return "", fmt.Errorf("%w: %w", ErrBadInput, err)
	}
	plain, hash, err := auth.NewRunnerToken()
	if err != nil {
		return "", err
	}
	a := store.Runner{Name: name, Labels: labels, Executors: executors, Enabled: true, TokenHash: hash}
	if err := s.deps.Store.AddRunner(ctx, a); errors.Is(err, store.ErrNameTaken) {
		return "", fmt.Errorf("%w: a runner called %s is there already", ErrConflict, name)
	} else if err != nil {
		return "", err
	}
	s.record(ctx, u.Name, "runner.add", name, RunnerDetail(&a))
	s.placesChanged(ctx)
	return plain, nil
}

// RunnerEdit is a change to a standing runner, from kipp runner set and the
// Runners page alike; a field left nil stays as it is.
type RunnerEdit struct {
	Name      string
	Labels    []string
	Executors *int
	Weight    *int
	Enabled   *bool
}

// EditRunner makes ed on the standing runner called name and keeps it. One
// no stage could be placed on is refused as ErrBadInput, and nothing kept;
// a new Name another runner has is ErrConflict, and a runner removed
// meanwhile is ErrNotFound and stays removed. The edit never writes the
// token, so one set meanwhile holds, and a runner online stays connected
// through a rename.
func EditRunner(ctx context.Context, st *store.Store, name string, ed RunnerEdit) (*store.Runner, error) {
	a, err := editedRunner(ctx, st, name, ed)
	if err != nil {
		return nil, err
	}
	return a, keepRunner(ctx, st, a)
}

func editedRunner(ctx context.Context, st *store.Store, name string, ed RunnerEdit) (*store.Runner, error) {
	a, err := st.Runner(ctx, name)
	if err != nil {
		return nil, missing(err)
	}
	if ed.Name != "" {
		a.Name = ed.Name
	}
	if ed.Labels != nil {
		a.Labels = ed.Labels
	}
	if ed.Executors != nil {
		a.Executors = *ed.Executors
	}
	if ed.Weight != nil {
		a.Weight = *ed.Weight
	}
	if ed.Enabled != nil {
		a.Enabled = *ed.Enabled
	}
	if err := runnerhub.CheckRunner(a.Name, a.Labels, a.Executors); err != nil {
		return nil, fmt.Errorf("%w: %w", ErrBadInput, err)
	}
	return a, nil
}

func keepRunner(ctx context.Context, st *store.Store, a *store.Runner) error {
	err := st.UpdateRunner(ctx, *a)
	if errors.Is(err, store.ErrNameTaken) {
		return fmt.Errorf("%w: a runner called %s is there already", ErrConflict, a.Name)
	}
	return missing(err)
}

// RenamedDetail is RunnerDetail of a runner that was called from before.
func RenamedDetail(from string, a *store.Runner) string {
	if from == a.Name {
		return RunnerDetail(a)
	}
	return "renamed from " + from + ", " + RunnerDetail(a)
}

// SetRunner changes a standing runner, in effect at once: a disabled one
// takes nothing new, and what runs past a lowered limit finishes.
func (s *Service) SetRunner(ctx context.Context, u *store.User, sess *store.Session, name string, ed RunnerEdit) error {
	if err := administersHere(u, sess); err != nil {
		return err
	}
	a, err := EditRunner(ctx, s.deps.Store, name, ed)
	if err != nil {
		return err
	}
	s.record(ctx, u.Name, "runner.set", a.Name, RenamedDetail(name, a))
	s.placesChanged(ctx)
	return nil
}

// SetRunnerEnabled enables a standing runner or drains it.
func (s *Service) SetRunnerEnabled(ctx context.Context, u *store.User, sess *store.Session, name string, on bool) error {
	return s.SetRunner(ctx, u, sess, name, RunnerEdit{Enabled: &on})
}

// SetBuiltIn keeps the built-in runner's limit, from kipp runner set and
// the Runners page alike. It is kept apart from the standing runners and
// outlives a restart: from then on it, not --executors, is the limit.
func SetBuiltIn(ctx context.Context, st *store.Store, executors int) error {
	if err := runnerhub.CheckBuiltIn(executors); err != nil {
		return fmt.Errorf("%w: %w", ErrBadInput, err)
	}
	return st.SetBuiltInExecutors(ctx, executors)
}

// SetBuiltInExecutors changes the built-in runner's limit, in effect at
// once and kept across restarts. A server that runs no stage of its own
// (--executors 0) has none to change: that is how it was started.
func (s *Service) SetBuiltInExecutors(ctx context.Context, u *store.User, sess *store.Session, executors int) error {
	if err := administersHere(u, sess); err != nil {
		return err
	}
	if s.deps.Dispatch.Executors() == 0 {
		return fmt.Errorf("%w: this server runs no stage itself (--executors 0), so its built-in runner has no limit to change", ErrConflict)
	}
	if err := SetBuiltIn(ctx, s.deps.Store, executors); err != nil {
		return err
	}
	s.deps.Dispatch.SetExecutors(executors)
	s.record(ctx, u.Name, "runner.set", runnerhub.BuiltIn, BuiltInDetail(executors))
	return nil
}

// BuiltInDetail is what the audit says of the built-in runner.
func BuiltInDetail(executors int) string { return fmt.Sprintf("executors %d", executors) }

// NewRunnerToken gives a standing runner a new token, the one time it is
// seen; the old one dies, and the runner that held it is refused.
func (s *Service) NewRunnerToken(ctx context.Context, u *store.User, sess *store.Session, name string) (string, error) {
	if err := administers(u, sess); err != nil {
		return "", err
	}
	plain, hash, err := auth.NewRunnerToken()
	if err != nil {
		return "", err
	}
	if err := keepToken(ctx, s.deps.Store, name, hash); err != nil {
		return "", err
	}
	s.record(ctx, u.Name, "runner.token", name, "the old token no longer works")
	return plain, nil
}

func keepToken(ctx context.Context, st *store.Store, name, hash string) error {
	return missing(st.SetRunnerToken(ctx, name, hash))
}

// DeleteRunner removes a standing runner: what it runs fails, and its token
// is refused.
func (s *Service) DeleteRunner(ctx context.Context, u *store.User, sess *store.Session, name string) error {
	if err := administersHere(u, sess); err != nil {
		return err
	}
	if err := s.deps.Store.DeleteRunner(ctx, name); err != nil {
		return missing(err)
	}
	s.record(ctx, u.Name, "runner.rm", name, "")
	s.placesChanged(ctx)
	return nil
}

// EngineDetail is what the audit says of an engine, from the pages and the
// command line alike: never a password, which the URL never holds.
func EngineDetail(e *store.Engine) string {
	var b strings.Builder
	fmt.Fprintf(&b, "%s, labels %s, max %d, %s", enginepool.Redact(e.URL), strings.Join(e.Labels, ","), e.Max, enabled(e.Enabled))
	for _, u := range enginepool.SecretUses(e) {
		fmt.Fprintf(&b, ", %s %s%s", u.Material, enginepool.SecretPrefix, u.Name)
	}
	return b.String()
}

// RunnerDetail is what the audit says of a runner: never its token.
func RunnerDetail(a *store.Runner) string {
	detail := fmt.Sprintf("labels %s, executors %d, %s", strings.Join(a.Labels, ","), a.Executors, enabled(a.Enabled))
	if a.Weight != 0 {
		detail += fmt.Sprintf(", weight %d", a.Weight)
	}
	return detail
}

func enabled(on bool) string {
	if on {
		return "enabled"
	}
	return "disabled"
}

// ParseLabels reads a form's comma-separated labels.
func ParseLabels(list string) ([]string, error) {
	labels, err := config.ParseLabels(list)
	if err != nil {
		return nil, fmt.Errorf("%w: labels: %w", ErrBadInput, err)
	}
	return labels, nil
}

func (a *API) engines(w http.ResponseWriter, r *http.Request, u *store.User) {
	es, err := a.svc.Engines(r.Context(), u)
	if err != nil {
		a.fail(w, r, err)
		return
	}
	out := make([]engineV1, 0, len(es))
	for _, e := range es {
		out = append(out, toEngineV1(e))
	}
	writeList(w, out, "")
}

func (a *API) runners(w http.ResponseWriter, r *http.Request, u *store.User) {
	as, err := a.svc.Runners(r.Context(), u)
	if err != nil {
		a.fail(w, r, err)
		return
	}
	builds, err := a.svc.BuildsByID(r.Context(), stageBuildIDs(as))
	if err != nil {
		a.fail(w, r, err)
		return
	}
	out := make([]runnerV1, 0, len(as))
	for _, ag := range as {
		out = append(out, toRunnerV1(ag, builds))
	}
	writeList(w, out, "")
}
