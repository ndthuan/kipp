package web

import (
	"bytes"
	"errors"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"

	"github.com/ndthuan/kipp/internal/api"
	"github.com/ndthuan/kipp/internal/config"
	"github.com/ndthuan/kipp/internal/jobstore"
	"github.com/ndthuan/kipp/internal/store"
)

const (
	createJobRoute  = "POST /admin/jobs"
	createFormRoute = "POST /admin/jobs/form"
	saveJobRoute    = "POST /jobs/{name}/edit"
	saveFormRoute   = "POST /jobs/{name}/form"
	disableRoute    = "POST /jobs/{name}/disable"
	enableRoute     = "POST /jobs/{name}/enable"
	renameRoute     = "POST /jobs/{name}/rename"
)

const historyPage = 20

const newJobTemplate = "name: my-job\ndescription: What this job does.\nstages:\n  build:\n    run: echo hello\n"

func (s *Site) jobEditRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /admin/jobs/new", s.withUser(s.newJob))
	mux.HandleFunc(createJobRoute, s.withUser(s.createJob))
	mux.HandleFunc(createFormRoute, s.withUser(s.createForm))
	mux.HandleFunc("GET "+deletedPath, s.withUser(s.deletedJobs))
	mux.HandleFunc("GET /jobs/{name}/edit", s.withUser(s.editJob))
	mux.HandleFunc(saveJobRoute, s.withUser(s.saveJob))
	mux.HandleFunc(saveFormRoute, s.withUser(s.saveForm))
	mux.HandleFunc(disableRoute, s.withUser(s.setDisabled(true)))
	mux.HandleFunc(enableRoute, s.withUser(s.setDisabled(false)))
	mux.HandleFunc("GET /jobs/{name}/delete", s.withUser(s.confirmDeleteJob))
	mux.HandleFunc("POST /jobs/{name}/delete", s.withUser(s.deleteJob))
	mux.HandleFunc("GET /jobs/{name}/rename", s.withUser(s.confirmRenameJob))
	mux.HandleFunc(renameRoute, s.withUser(s.renameJob))
	mux.HandleFunc("GET /jobs/{name}/history", s.withUser(s.jobHistory))
	mux.HandleFunc("POST /jobs/{name}/history/{id}/restore", s.withUser(s.restoreJob))
	mux.HandleFunc("POST /jobs/{name}/resolve", s.withUser(s.resolveJob))
}

func jobPath(name string) string { return "/jobs/" + url.PathEscape(name) }

func jobPage(r *http.Request) string { return jobPath(r.PathValue("name")) }

func editPage(r *http.Request) string { return jobPage(r) + "/edit" }

func formPage(r *http.Request) string { return editPage(r) + "?mode=form" }

func historyOf(r *http.Request) string { return jobPage(r) + "/history" }

func jobRefusal(err error) (int, string) {
	var refused *config.Errors
	var write *jobstore.WriteError
	switch {
	case errors.As(err, &refused):
		return http.StatusUnprocessableEntity, "The job was refused: " + err.Error()
	case errors.As(err, &write):
		return http.StatusInternalServerError, "The job file could not be written, and nothing changed: " + err.Error()
	case errors.Is(err, jobstore.ErrEditsOff):
		return http.StatusConflict, "Job edits are off on this server (kipp serve --job-edits off)."
	case errors.Is(err, jobstore.ErrStale), errors.Is(err, jobstore.ErrPreconditionRequired):
		return http.StatusPreconditionFailed, "The job changed since this page was opened. Open it again to see the change, then make yours."
	case errors.Is(err, jobstore.ErrFilesChanged):
		return http.StatusConflict, "The job file changed on disk since kipp read it. Reload the job files first."
	case errors.Is(err, jobstore.ErrExists):
		return http.StatusConflict, "A job of that name exists already."
	case errors.Is(err, jobstore.ErrDeletion):
		return http.StatusConflict, "That version is a deletion. Restore the version before it."
	case errors.Is(err, jobstore.ErrNoJob), errors.Is(err, jobstore.ErrNoConflict):
		return http.StatusNotFound, "There is nothing here, or nothing you may see."
	}
	return 0, ""
}

type jobError struct {
	Line int
	Text string
}

var lineRe = regexp.MustCompile(`\bline (\d+):\s*`)

func jobErrors(err error) []jobError {
	items := []error{err}
	if refused, ok := errors.AsType[*config.Errors](err); ok {
		items = refused.Items
	}
	var out []jobError
	for _, item := range items {
		for part := range strings.SplitSeq(item.Error(), "\n") {
			if part = strings.TrimSpace(part); part != "" && !strings.HasSuffix(part, "unmarshal errors:") {
				out = append(out, lineOf(part))
			}
		}
	}
	return out
}

func lineOf(msg string) jobError {
	m := lineRe.FindStringSubmatchIndex(msg)
	if m == nil {
		return jobError{Text: msg}
	}
	n, _ := strconv.Atoi(msg[m[2]:m[3]])
	text := msg[:m[0]] + msg[m[1]:]
	if head, rest, ok := strings.Cut(text, ".yml: "); ok && config.ValidName(head) {
		text = rest
	}
	return jobError{Line: n, Text: strings.TrimPrefix(text, "yaml: ")}
}

type tabsView struct {
	Job, Current string
	Edit         bool
}

const formMode = "form"

var jobFormFields = []string{"description", "group", "disabled", "cron", "timeout", "concurrency", "version", "block",
	"param.name", "param.type", "param.default", "param.options", "param.description", "env.name", "env.value", "secret",
	"stage.was", "stage.name", "stage.run", "stage.needs", "stage.runs_on"}

type editorData struct {
	Job, YAML, Version string
	Name               string
	Mode               string
	Form               config.Form
	FormOff            bool
	Comments           map[string]bool
	Errors             []jobError
	Stale              bool
	Newer              string
	Sides              sidesView
	Notice             string
	Tabs               tabsView
}

func (s *Site) editor(w http.ResponseWriter, r *http.Request, code int, d editorData) {
	title, here := "New job", "/jobs"
	if d.Job != "" {
		title = "Edit " + d.Job
		d.Tabs = tabsView{Job: d.Job, Current: "edit", Edit: true}
	}
	s.render(w, r, "jobedit", code, page{Title: title, Here: here, Job: d.Job, Data: d})
}

func postedText(r *http.Request, field string) string {
	return strings.ReplaceAll(r.PostFormValue(field), "\r\n", "\n")
}

func (s *Site) editsOn(u *store.User) error {
	if !u.Admin {
		return api.ErrForbidden
	}
	if s.api.Service().JobEditMode() == jobstore.Off {
		return jobstore.ErrEditsOff
	}
	return nil
}

func (s *Site) newJob(w http.ResponseWriter, r *http.Request, u *store.User) {
	if err := s.editsOn(u); err != nil {
		s.fail(w, r, err)
		return
	}
	e := editorData{YAML: newJobTemplate}
	if r.URL.Query().Get("mode") != "yaml" {
		e.Mode = formMode
		e.Form, _ = config.FormOf([]byte(newJobTemplate))
		e.Name, _ = config.NameOf([]byte(newJobTemplate))
	}
	s.editor(w, r, http.StatusOK, e)
}

func (s *Site) createForm(w http.ResponseWriter, r *http.Request, u *store.User) {
	if err := s.editsOn(u); err != nil {
		s.fail(w, r, err)
		return
	}
	e := editorData{Mode: formMode, Form: postedForm(r.PostForm), Name: strings.TrimSpace(r.PostFormValue("name"))}
	formView(&e, []byte(newJobTemplate))
	text, err := config.WithName([]byte(newJobTemplate), e.Name)
	if err == nil {
		text, err = config.WithForm(text, e.Form)
	}
	if err == nil {
		_, err = s.api.Service().CreateJob(r.Context(), u, api.SessionFrom(r.Context()), e.Name, text, store.HowWeb)
	}
	if err != nil {
		s.editorRefused(w, r, e, err)
		return
	}
	done(w, r, jobPath(e.Name), "job-created")
}

func (s *Site) createJob(w http.ResponseWriter, r *http.Request, u *store.User) {
	if err := s.editsOn(u); err != nil {
		s.fail(w, r, err)
		return
	}
	text := postedText(r, "yaml")
	name, err := config.NameOf([]byte(text))
	if err != nil {
		s.editor(w, r, http.StatusUnprocessableEntity, editorData{YAML: text, Errors: jobErrors(err)})
		return
	}
	if _, err := s.api.Service().CreateJob(r.Context(), u, api.SessionFrom(r.Context()), name, []byte(text), store.HowWeb); err != nil {
		s.editorRefused(w, r, editorData{YAML: text}, err)
		return
	}
	done(w, r, jobPath(name), "job-created")
}

func (s *Site) editJob(w http.ResponseWriter, r *http.Request, u *store.User) {
	name := r.PathValue("name")
	err := s.editsOn(u)
	var d jobstore.Definition
	if err == nil {
		d, err = s.api.Service().JobDefinition(r.Context(), u, name)
	}
	if err != nil {
		s.fail(w, r, err)
		return
	}
	e := editorData{Job: name, YAML: string(d.Text), Version: d.Hash}
	if r.URL.Query().Get("mode") == formMode {
		e.Mode = formMode
		var ferr error
		e.Form, ferr = config.FormOf(d.Text)
		e.FormOff, e.Comments = ferr != nil, config.FormComments(d.Text)
	}
	s.editor(w, r, http.StatusOK, e)
}

func postedForm(values url.Values) config.Form {
	field := func(name string) string { return strings.TrimSpace(values.Get(name)) }
	f := config.Form{
		Description: field("description"), Group: field("group"), Disabled: field("disabled") == "true",
		Cron: field("cron"), Timeout: field("timeout"), Concurrency: field("concurrency"),
		Params: postedParams(values), Env: postedEnv(values), Secrets: postedSecrets(values), Stages: postedStages(values),
	}
	for _, b := range values["block"] {
		switch b {
		case "params":
			f.EditParams = true
		case "env":
			f.EditEnv = true
		case "secrets":
			f.EditSecrets = true
		case "stages":
			f.EditStages = true
		}
	}
	return f
}

func cellOf(values url.Values) func(string, int) string {
	return func(name string, i int) string {
		if i < len(values[name]) {
			return strings.ReplaceAll(values[name][i], "\r\n", "\n")
		}
		return ""
	}
}

func postedParams(values url.Values) []config.FormParam {
	cell := cellOf(values)
	var out []config.FormParam
	for i := range values["param.name"] {
		p := config.FormParam{Name: cell("param.name", i), Default: cell("param.default", i),
			Options: cell("param.options", i), Description: cell("param.description", i)}
		if p != (config.FormParam{}) {
			p.Type = cell("param.type", i)
			out = append(out, p)
		}
	}
	return out
}

func postedEnv(values url.Values) []config.FormEnv {
	cell := cellOf(values)
	var out []config.FormEnv
	for i := range values["env.name"] {
		if e := (config.FormEnv{Name: cell("env.name", i), Value: cell("env.value", i)}); e != (config.FormEnv{}) {
			out = append(out, e)
		}
	}
	return out
}

func postedSecrets(values url.Values) []string {
	var out []string
	for _, name := range values["secret"] {
		if strings.TrimSpace(name) != "" {
			out = append(out, name)
		}
	}
	return out
}

func postedStages(values url.Values) []config.FormStage {
	cell := cellOf(values)
	var out []config.FormStage
	for i := range values["stage.name"] {
		st := config.FormStage{Name: cell("stage.name", i), Run: cell("stage.run", i), Needs: cell("stage.needs", i), RunsOn: cell("stage.runs_on", i)}
		if st != (config.FormStage{}) {
			st.Was = cell("stage.was", i)
			out = append(out, st)
		}
	}
	return out
}

func formView(e *editorData, text []byte) {
	now, err := config.FormOf(text)
	e.FormOff, e.Comments = err != nil, config.FormComments(text)
	if !e.Form.EditParams {
		e.Form.Params = now.Params
	}
	if !e.Form.EditEnv {
		e.Form.Env = now.Env
	}
	if !e.Form.EditSecrets {
		e.Form.Secrets = now.Secrets
	}
	if !e.Form.EditStages {
		e.Form.Stages = now.Stages
	}
}

func (s *Site) saveForm(w http.ResponseWriter, r *http.Request, u *store.User) {
	name, version := r.PathValue("name"), r.PostFormValue("version")
	e := editorData{Job: name, Mode: formMode, Form: postedForm(r.PostForm), Version: version}
	err := s.editsOn(u)
	var d jobstore.Definition
	if err == nil {
		d, err = s.api.Service().JobDefinition(r.Context(), u, name)
	}
	if err != nil {
		s.fail(w, r, err)
		return
	}
	formView(&e, d.Text)
	text, err := config.WithForm(d.Text, e.Form)
	if err != nil {
		s.editorRefused(w, r, e, err)
		return
	}
	if !bytes.Equal(text, d.Text) || version != d.Hash {
		if _, err := s.api.Service().ReplaceJob(r.Context(), u, api.SessionFrom(r.Context()), name, text, version, store.HowWeb); err != nil {
			s.editorRefused(w, r, e, err)
			return
		}
	}
	done(w, r, jobPath(name), "job-saved")
}

func (s *Site) saveJob(w http.ResponseWriter, r *http.Request, u *store.User) {
	name, text := r.PathValue("name"), postedText(r, "yaml")
	_, err := s.api.Service().ReplaceJob(r.Context(), u, api.SessionFrom(r.Context()), name, []byte(text), r.PostFormValue("version"), store.HowWeb)
	if err != nil {
		s.editorRefused(w, r, editorData{Job: name, YAML: text, Version: r.PostFormValue("version")}, err)
		return
	}
	done(w, r, jobPath(name), "job-saved")
}

func (s *Site) setDisabled(on bool) func(http.ResponseWriter, *http.Request, *store.User) {
	notice := "job-enabled"
	if on {
		notice = "job-disabled"
	}
	return func(w http.ResponseWriter, r *http.Request, u *store.User) {
		name := r.PathValue("name")
		if _, err := s.api.Service().SetJobDisabled(r.Context(), u, api.SessionFrom(r.Context()), name, on, r.PostFormValue("version"), store.HowWeb); err != nil {
			s.fail(w, r, err)
			return
		}
		done(w, r, jobPath(name), notice)
	}
}

func (s *Site) editorRefused(w http.ResponseWriter, r *http.Request, d editorData, err error) {
	_, refused := errors.AsType[*config.Errors](err)
	stale := errors.Is(err, jobstore.ErrStale) || errors.Is(err, jobstore.ErrPreconditionRequired)
	switch {
	case stale && d.Job != "":
		now, rerr := s.api.Service().JobDefinition(r.Context(), api.UserFrom(r.Context()), d.Job)
		if rerr != nil {
			s.fail(w, r, rerr)
			return
		}
		d.Stale, d.Newer, d.Version = true, string(now.Text), now.Hash
		right := "Your text"
		if d.Mode == formMode {
			right, d.YAML = "The job with your form", d.Newer
			if mine, err := config.WithForm(now.Text, d.Form); err == nil {
				d.YAML = string(mine)
			}
		}
		d.Sides = sidesView{Left: "The job now", Right: right, Rows: sides(d.Newer, d.YAML)}
		s.editor(w, r, http.StatusPreconditionFailed, d)
	case refused:
		d.Errors = jobErrors(err)
		s.editor(w, r, http.StatusUnprocessableEntity, d)
	case errors.Is(err, jobstore.ErrExists):
		_, msg := jobRefusal(err)
		d.Errors = []jobError{{Text: msg}}
		s.editor(w, r, http.StatusConflict, d)
	default:
		s.fail(w, r, err)
	}
}

func (s *Site) editorAfterSudo(w http.ResponseWriter, r *http.Request, d sudoData) {
	e := editorData{Notice: "Your password is confirmed. Nothing was changed yet: send the job again."}
	values := url.Values{}
	for _, c := range d.Carry {
		values.Add(strings.TrimPrefix(c.Name, carryPrefix), c.Value)
	}
	e.YAML, e.Version = strings.ReplaceAll(values.Get("yaml"), "\r\n", "\n"), values.Get("version")
	if d.Action == saveJobRoute || d.Action == saveFormRoute {
		if !config.ValidName(d.About) {
			s.fail(w, r, api.ErrNotFound)
			return
		}
		e.Job = d.About
	}
	if d.Action == createFormRoute {
		e.Mode, e.Form, e.Name = formMode, postedForm(values), values.Get("name")
		formView(&e, []byte(newJobTemplate))
	}
	if d.Action == saveFormRoute {
		e.Mode, e.Form = formMode, postedForm(values)
		now, err := s.api.Service().JobDefinition(r.Context(), api.UserFrom(r.Context()), e.Job)
		if err != nil {
			s.fail(w, r, err)
			return
		}
		formView(&e, now.Text)
	}
	s.editor(w, r, http.StatusOK, e)
}

func (s *Site) confirmDeleteJob(w http.ResponseWriter, r *http.Request, u *store.User) {
	name := r.PathValue("name")
	err := s.editsOn(u)
	var d jobstore.Definition
	if err == nil {
		d, err = s.api.Service().JobDefinition(r.Context(), u, name)
	}
	if err != nil {
		s.fail(w, r, err)
		return
	}
	lines := []string{"Nothing starts it any more. Its builds and logs stay until retention removes them, and its versions stay: Deleted jobs, in the user menu, can restore it."}
	if d.Origin != jobstore.FromStore {
		lines = append(lines, "It has a job file. In store mode the file stays and the deletion is kept over it; in files mode the file is removed.")
	}
	s.confirm(w, r, "/jobs", confirmData{
		Heading: "Delete the job " + name + "?", Lines: lines,
		Button: "Delete " + name, Back: jobPath(name),
		Hidden: []hiddenField{{"version", d.Hash}},
	})
}

func (s *Site) deleteJob(w http.ResponseWriter, r *http.Request, u *store.User) {
	name := r.PathValue("name")
	if err := s.api.Service().DeleteJob(r.Context(), u, api.SessionFrom(r.Context()), name, r.PostFormValue("version"), store.HowWeb); err != nil {
		s.fail(w, r, err)
		return
	}
	done(w, r, "/admin/jobs/deleted", "job-deleted")
}

func (s *Site) confirmRenameJob(w http.ResponseWriter, r *http.Request, u *store.User) {
	name := r.PathValue("name")
	err := s.editsOn(u)
	var d jobstore.Definition
	if err == nil {
		d, err = s.api.Service().JobDefinition(r.Context(), u, name)
	}
	if err != nil {
		s.fail(w, r, err)
		return
	}
	lines := []string{
		"Its builds keep their numbers, with their logs, artifacts, test results and metrics, and the next build takes the next number. Its versions, its permissions and its secrets' scopes follow it, and links by the old name lead to the new one.",
		"A build of it that is queued or running refuses the rename: let it end first.",
	}
	if d.Origin != jobstore.FromStore {
		lines = append(lines, "It has a job file. In files mode the file is renamed; in store mode it stays, with a deletion kept over it.")
	}
	s.confirm(w, r, jobPath(name), confirmData{
		Heading: "Rename the job " + name, Lines: lines,
		Input:  &textInput{Name: "to", Label: "New name", Help: "Lower-case letters, digits, dot, dash and underscore."},
		Button: "Rename " + name, Back: jobPath(name),
		Hidden: []hiddenField{{"version", d.Hash}},
	})
}

func (s *Site) renameJob(w http.ResponseWriter, r *http.Request, u *store.User) {
	to := strings.TrimSpace(r.PostFormValue("to"))
	if _, err := s.api.Service().RenameJob(r.Context(), u, api.SessionFrom(r.Context()), r.PathValue("name"), to, r.PostFormValue("version"), store.HowWeb); err != nil {
		s.fail(w, r, err)
		return
	}
	done(w, r, jobPath(to), "job-renamed")
}

type versionRow struct {
	V          *store.JobVersion
	Diff       diffView
	First      bool
	Restorable bool
}

type historyData struct {
	Job      string
	Tabs     tabsView
	Serves   bool
	Version  string
	Edits    bool
	Versions []versionRow
	Older    int64
	Paged    bool
	Notice   string
}

func (s *Site) jobHistory(w http.ResponseWriter, r *http.Request, u *store.User) {
	name, svc := r.PathValue("name"), s.api.Service()
	before, err := beforeVersion(r)
	var found []*store.JobVersion
	var more bool
	if err == nil {
		found, more, err = svc.JobVersions(r.Context(), u, name, before, historyPage+1)
	}
	if err == nil && len(found) == 0 {
		err = api.ErrNotFound
	}
	if err != nil {
		s.fail(w, r, err)
		return
	}
	edits := svc.JobEditMode() != jobstore.Off
	d := historyData{Job: name, Edits: edits, Paged: before > 0, Notice: noticeOf(r), Tabs: tabsView{Job: name, Current: "history", Edit: edits}}
	if now, err := svc.JobDefinition(r.Context(), u, name); err == nil {
		d.Serves, d.Version = true, now.Hash
	}
	shown := found[:min(len(found), historyPage)]
	if len(found) > historyPage || more {
		d.Older = shown[len(shown)-1].ID
	}
	for i, v := range shown {
		row := versionRow{V: v, First: i+1 == len(found) && !more, Restorable: edits && !v.Deleted && (!d.Serves || v.Hash != d.Version)}
		prev := ""
		if i+1 < len(found) {
			prev = found[i+1].Text
		}
		row.Diff = diffOf(prev, v.Text)
		d.Versions = append(d.Versions, row)
	}
	s.render(w, r, "jobhistory", http.StatusOK, page{Title: "History of " + name, Here: "/jobs", Job: name, Data: d})
}

func beforeVersion(r *http.Request) (int64, error) {
	v := r.URL.Query().Get("before")
	if v == "" {
		return 0, nil
	}
	n, err := strconv.ParseInt(v, 10, 64)
	if err != nil || n < 1 {
		return 0, api.ErrNotFound
	}
	return n, nil
}

func (s *Site) restoreJob(w http.ResponseWriter, r *http.Request, u *store.User) {
	name := r.PathValue("name")
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		s.fail(w, r, api.ErrNotFound)
		return
	}
	if _, err := s.api.Service().RestoreJob(r.Context(), u, api.SessionFrom(r.Context()), name, id, r.PostFormValue("version")); err != nil {
		s.fail(w, r, err)
		return
	}
	done(w, r, jobPath(name), "job-restored")
}

func (s *Site) resolveJob(w http.ResponseWriter, r *http.Request, u *store.User) {
	name, keep := r.PathValue("name"), r.PostFormValue("keep")
	if err := s.api.Service().ResolveJob(r.Context(), u, api.SessionFrom(r.Context()), name, keep); err != nil {
		s.fail(w, r, err)
		return
	}
	done(w, r, jobPath(name), "kept-"+keep)
}

const deletedPath = "/admin/jobs/deleted"

type deletedData struct {
	Jobs   []api.GoneJob
	Notice string
}

func (s *Site) deletedJobs(w http.ResponseWriter, r *http.Request, u *store.User) {
	gone, err := s.api.Service().GoneJobs(r.Context(), u)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	s.render(w, r, "jobsdeleted", http.StatusOK, page{Title: "Deleted jobs", Here: deletedPath, Data: deletedData{Jobs: gone, Notice: noticeOf(r)}})
}

func (s *Site) jobEdits(r *http.Request, u *store.User, d *jobData) error {
	d.Notice = noticeOf(r)
	if !u.Admin || d.View.Source == "" {
		return nil
	}
	svc := s.api.Service()
	d.EditsOff = svc.JobEditMode() == jobstore.Off
	d.Tabs = &tabsView{Job: d.View.Name, Current: "builds", Edit: !d.EditsOff}
	if !d.EditsOff && d.View.Job != nil {
		if def, err := svc.JobDefinition(r.Context(), u, d.View.Name); err == nil {
			d.Version = def.Hash
		}
	}
	if !d.View.EditWaits {
		return nil
	}
	cs, err := svc.JobConflicts(r.Context(), u)
	if err != nil {
		return err
	}
	d.Conflict = conflictOf(cs, d.View.Name)
	return nil
}

type conflictView struct {
	Reason                 string
	FileGone, EditDeletion bool
	Sides                  sidesView
}

func conflictOf(cs []jobstore.Conflict, name string) *conflictView {
	for _, c := range cs {
		if c.Job != name {
			continue
		}
		v := &conflictView{Reason: c.Reason, FileGone: c.File == nil, EditDeletion: c.Edit.Deleted}
		edit := ""
		if !c.Edit.Deleted {
			edit = c.Edit.Text
		}
		v.Sides = sidesView{Left: "The job file", Right: "Your edit", Rows: sides(string(c.File), edit)}
		return v
	}
	return nil
}
