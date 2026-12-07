package api

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"net/http"
	"slices"

	"github.com/ndthuan/kipp/internal/config"
	"github.com/ndthuan/kipp/internal/jobstore"
	"github.com/ndthuan/kipp/internal/problem"
	"github.com/ndthuan/kipp/internal/store"
)

// JobRenamed is what a rename did: the job as it now serves, every job
// moved (the job itself, and the repos and children of an owner or
// multibranch job), old name to new, and what could not follow it.
type JobRenamed struct {
	Definition jobstore.Definition
	From       string
	Moved      map[string]string
	Notes      []string
}

// RenameJob gives the job old the name name, when ifMatch is its ETag:
// every build, log, artifact, test result, metric, counter, version and
// grant kept under the old name, and under the names of its repos and
// children, moves with it in one transaction. A build of any of them that
// is queued or running refuses it.
func (s *Service) RenameJob(ctx context.Context, u *store.User, sess *store.Session, old, name, ifMatch, how string) (*JobRenamed, error) {
	js, err := s.jobStore(editsJobs(u, sess))
	if err == nil {
		err = s.ownJob(old)
	}
	if err != nil {
		return nil, err
	}
	snap := s.deps.Dispatch.Snapshot()
	r := &store.Rename{
		Taken:      func(n string) bool { return s.deps.Dispatch.Snapshot().Jobs[n] != nil },
		KeepStores: namedStores(snap),
		Files:      s.deps.Dispatch.MoveJobDirs,
	}
	if r.Secrets, err = s.movedSecrets(ctx, old, name); err != nil {
		return nil, err
	}
	var v *store.JobVersion
	err = s.deps.Dispatch.Hold(func() error {
		var err error
		v, err = js.Rename(ctx, old, name, ifMatch, jobstore.Who{Author: u.Name, How: how}, r)
		return err
	})
	if err != nil {
		return nil, err
	}
	s.record(ctx, u.Name, "job.rename", name, fmt.Sprintf("renamed from %s, version %d, %d jobs moved", old, v.ID, len(r.Moved)))
	d, err := js.Definition(name)
	return &JobRenamed{Definition: d, From: old, Moved: r.Moved, Notes: renameNotes(snap.Jobs[old], old, name)}, err
}

func namedStores(snap *config.Snapshot) map[string]bool {
	out := map[string]bool{}
	for _, j := range snap.Jobs {
		if j.Metrics != nil && j.Metrics.Store != "" {
			out[j.Metrics.Store] = true
		}
	}
	return out
}

func (s *Service) movedSecrets(ctx context.Context, old, name string) ([]store.MovedSecret, error) {
	from, to := config.WebhookSecret(old), config.WebhookSecret(name)
	if s.deps.Open == nil || s.deps.Seal == nil || from == to {
		return nil, nil
	}
	sealed, err := s.deps.Store.Secret(ctx, from)
	if errors.Is(err, store.ErrNotFound) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	plain, err := s.deps.Open(from, sealed)
	if err != nil {
		return nil, err
	}
	if sealed, err = s.deps.Seal(to, plain); err != nil {
		return nil, err
	}
	return []store.MovedSecret{{From: from, To: to, Sealed: sealed}}, nil
}

func renameNotes(was *config.Job, old, name string) []string {
	notes := []string{}
	if was == nil {
		return notes
	}
	if was.IsParent() || was.IsOwner() {
		notes = append(notes, fmt.Sprintf("New builds report their commit statuses as kipp/%s; the statuses GitHub already holds stay under kipp/%s.", name, old))
	}
	if was.Triggers.Webhook != nil || was.IsParent() || was.IsOwner() {
		line := fmt.Sprintf("Deliveries to the webhook URL of %s are taken as %s; point the webhook at the URL of %s.", old, name, name)
		if was.IsOwner() {
			line += " kipp moves the webhooks it manages itself at the next scan."
		}
		notes = append(notes, line)
	}
	return notes
}

type renameBody struct {
	Name string `json:"name"`
}

type movedJSON struct {
	From string `json:"from"`
	To   string `json:"to"`
}

type renamedJSON struct {
	definitionJSON
	From  string      `json:"from"`
	Moved []movedJSON `json:"moved"`
	Notes []string    `json:"notes"`
}

func (a *API) renameJob(w http.ResponseWriter, r *http.Request, u *store.User) {
	var b renameBody
	empty, err := optionalBody(r, &b)
	if err == nil && (empty || b.Name == "") {
		err = fmt.Errorf("%w: the body is {\"name\": \"<the new name>\"}", ErrBadInput)
	}
	if err != nil {
		a.fail(w, r, err)
		return
	}
	done, err := a.svc.RenameJob(r.Context(), u, SessionFrom(r.Context()), r.PathValue("name"), b.Name, r.Header.Get("If-Match"), store.HowAPI)
	if err != nil {
		a.failRename(w, r, err)
		return
	}
	d := done.Definition
	out := renamedJSON{
		Name: d.Job, YAML: string(d.Text), ETag: etagOf(d.Hash), Source: string(d.Origin), Conflict: d.Conflict,
		From: done.From, Moved: []movedJSON{}, Notes: done.Notes,
	}
	for _, from := range slices.Sorted(maps.Keys(done.Moved)) {
		out.Moved = append(out.Moved, movedJSON{From: from, To: done.Moved[from]})
	}
	w.Header().Set("ETag", etagOf(d.Hash))
	w.Header().Set("Location", PrefixV1+"/jobs/"+d.Job+"/definition")
	writeJSON(w, http.StatusOK, out)
}

func (a *API) failRename(w http.ResponseWriter, r *http.Request, err error) {
	if errors.Is(err, store.ErrBusy) || errors.Is(err, store.ErrNameTaken) {
		problem.Write(w, problem.Conflict, err.Error())
		return
	}
	a.failJob(w, r, err)
}
