package cli

import (
	"context"
	"errors"
	"fmt"
	"io"
	"slices"
	"strings"

	"github.com/ndthuan/kipp/internal/api"
	"github.com/ndthuan/kipp/internal/auth"
	"github.com/ndthuan/kipp/internal/config"
	"github.com/ndthuan/kipp/internal/runnerd"
	"github.com/ndthuan/kipp/internal/runnerhub"
	"github.com/ndthuan/kipp/internal/store"
)

const runnerUsage = `runner --url <server> --workdir <dir> [--token <token> | --token -] [--shell sh]
       kipp runner add <name> --labels <a,b> [--executors N] [--weight N] --data <dir>
       kipp runner set <name> [--name <new>] [--labels <a,b>] [--executors N] [--weight N] [--disable | --enable] --data <dir>
       kipp runner token <name> --data <dir>
       kipp runner rm <name> --data <dir>
       kipp runner ls --data <dir>

kipp runner with --url runs a standing runner on this machine: it dials the server, which says
its name and labels, and runs the stages placed on it. The token is --token, - to read it from
stdin, or KIPP_RUNNER_TOKEN. It runs the server's own version. The others register runners on
the server's data directory; a running server takes a change at its next reload. --disable
drains a runner: it takes nothing new, and what it runs finishes. --weight N ranks a runner: of the
runners that match a stage and have a free executor, the highest weight takes it (default 0). kipp runner set built-in
--executors N sets the server's own limit, which it keeps over --executors from its next reload.`

var runnerAdmin = []string{"add", "set", "token", "rm", "ls"}

func cmdRunner(args []string, stdin io.Reader, stdout, stderr io.Writer) int {
	if len(args) == 0 || !isRunnerAdmin(args) {
		if len(args) == 0 {
			say(stderr, "usage: kipp %s", runnerUsage)
			return 2
		}
		return runnerd.Main(args, stdin, stderr)
	}
	fs := newFlags(runnerUsage, stderr)
	data := fs.String("data", "", "the server's data `directory` (required)")
	rename := fs.String("name", "", "a new `name` for the runner, which keeps its token")
	labels := fs.String("labels", "", "`labels`, comma-separated, a stage's runs_on chooses the runner by")
	executors := fs.Int("executors", 1, "how many stages it runs at once, 0 for no limit; of the runner built-in, the server's own limit, at least 1")
	weight := fs.Int("weight", 0, "its rank in placement: of the runners that match a stage and are free, the highest takes it; equal weights go to the one idle longest")
	disable := fs.Bool("disable", false, "take nothing new; what runs finishes")
	enable := fs.Bool("enable", false, "take stages again")
	positional, err := parseArgs(fs, args)
	if err != nil {
		return exitFor(err)
	}
	af := runnerFlags{name: *rename, labels: *labels, executors: *executors, weight: *weight, disable: *disable, enable: *enable, given: given(fs)}
	return onStore("runner", *data, fs.Usage, stderr, runnerAction(positional, af, stdout))
}

var runnerSwitches = []string{"disable", "enable"}

func isRunnerAdmin(args []string) bool {
	value := false
	for _, a := range args {
		switch {
		case value:
			value = false
		case strings.HasPrefix(a, "-"):
			value = !strings.Contains(a, "=") && !slices.Contains(runnerSwitches, strings.TrimLeft(a, "-"))
		case slices.Contains(runnerAdmin, a):
			return true
		}
	}
	return false
}

type runnerFlags struct {
	name            string
	labels          string
	executors       int
	weight          int
	disable, enable bool
	given           map[string]bool
}

func runnerAction(args []string, af runnerFlags, stdout io.Writer) action {
	switch {
	case len(args) == 2 && args[0] == "add":
		return func(ctx context.Context, st *store.Store) error { return runnerAdd(ctx, st, args[1], af, stdout) }
	case len(args) == 2 && args[0] == "set":
		return func(ctx context.Context, st *store.Store) error { return runnerSet(ctx, st, args[1], af) }
	case len(args) == 2 && args[0] == "token":
		return func(ctx context.Context, st *store.Store) error { return runnerToken(ctx, st, args[1], stdout) }
	case len(args) == 2 && args[0] == "rm":
		return func(ctx context.Context, st *store.Store) error { return runnerRm(ctx, st, args[1]) }
	case len(args) == 1 && args[0] == "ls":
		return func(ctx context.Context, st *store.Store) error { return runnerLs(ctx, st, stdout) }
	}
	return nil
}

func runnerAdd(ctx context.Context, st *store.Store, name string, af runnerFlags, stdout io.Writer) error {
	if _, err := st.Runner(ctx, name); err == nil {
		return refused("a runner called " + name + " is there already: kipp runner set changes it")
	} else if !errors.Is(err, store.ErrNotFound) {
		return err
	}
	if !af.given["labels"] {
		return refused("runner add needs --labels")
	}
	a := &store.Runner{Name: name, Executors: 1, Enabled: true}
	if err := af.apply(a); err != nil {
		return err
	}
	plain, hash, err := auth.NewRunnerToken()
	if err != nil {
		return err
	}
	a.TokenHash = hash
	if err := st.AddRunner(ctx, *a); errors.Is(err, store.ErrNameTaken) {
		return refused("a runner called " + name + " is there already: kipp runner set changes it")
	} else if err != nil {
		return err
	}
	say(stdout, "token for runner %s, shown once:\n%s", name, plain)
	return record(ctx, st, "runner.add", name, api.RunnerDetail(a))
}

func runnerSet(ctx context.Context, st *store.Store, name string, af runnerFlags) error {
	if name == runnerhub.BuiltIn {
		return builtInSet(ctx, st, af)
	}
	ed, err := af.edit()
	if err != nil {
		return err
	}
	a, err := api.EditRunner(ctx, st, name, ed)
	switch {
	case errors.Is(err, api.ErrNotFound):
		return fmt.Errorf("no runner called %s", name)
	case errors.Is(err, api.ErrBadInput):
		return refused(strings.TrimPrefix(err.Error(), api.ErrBadInput.Error()+": "))
	case errors.Is(err, api.ErrConflict):
		return refused(strings.TrimPrefix(err.Error(), api.ErrConflict.Error()+": "))
	case err != nil:
		return err
	}
	return record(ctx, st, "runner.set", a.Name, api.RenamedDetail(name, a))
}

func builtInSet(ctx context.Context, st *store.Store, af runnerFlags) error {
	if af.given["name"] || af.given["labels"] || af.given["weight"] || af.disable || af.enable || !af.given["executors"] {
		return refused("the built-in runner takes --executors alone: stages that name no runs_on run on it")
	}
	if err := api.SetBuiltIn(ctx, st, af.executors); err != nil {
		return refused(strings.TrimPrefix(err.Error(), api.ErrBadInput.Error()+": "))
	}
	return record(ctx, st, "runner.set", runnerhub.BuiltIn, api.BuiltInDetail(af.executors))
}

func (af runnerFlags) edit() (api.RunnerEdit, error) {
	ed := api.RunnerEdit{Name: af.name}
	if af.disable && af.enable {
		return ed, refused("--disable or --enable, not both")
	}
	if af.given["labels"] {
		labels, err := config.ParseLabels(af.labels)
		if err != nil {
			return ed, refused("--labels " + err.Error())
		}
		ed.Labels = labels
	}
	if af.given["executors"] {
		ed.Executors = &af.executors
	}
	if af.given["weight"] {
		ed.Weight = &af.weight
	}
	if af.disable || af.enable {
		on := af.enable
		ed.Enabled = &on
	}
	return ed, nil
}

func (af runnerFlags) apply(a *store.Runner) error {
	if af.given["name"] {
		return refused("--name renames a runner with kipp runner set; kipp runner add takes the name as its argument")
	}
	ed, err := af.edit()
	if err != nil {
		return err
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
		return refused(err.Error())
	}
	return nil
}

func runnerToken(ctx context.Context, st *store.Store, name string, stdout io.Writer) error {
	if _, err := findRunner(ctx, st, name); err != nil {
		return err
	}
	plain, hash, err := auth.NewRunnerToken()
	if err != nil {
		return err
	}
	if err := st.SetRunnerToken(ctx, name, hash); err != nil {
		return err
	}
	say(stdout, "token for runner %s, shown once:\n%s", name, plain)
	return record(ctx, st, "runner.token", name, "the old token no longer works")
}

func runnerRm(ctx context.Context, st *store.Store, name string) error {
	if err := st.DeleteRunner(ctx, name); errors.Is(err, store.ErrNotFound) {
		return fmt.Errorf("no runner called %s", name)
	} else if err != nil {
		return err
	}
	return record(ctx, st, "runner.rm", name, "")
}

func runnerLs(ctx context.Context, st *store.Store, stdout io.Writer) error {
	as, err := st.Runners(ctx)
	if err != nil {
		return err
	}
	for _, a := range as {
		seen := "never seen"
		if a.LastSeenAt != nil {
			seen = fmt.Sprintf("seen %s, %s/%s, kipp %s", a.LastSeenAt.Local().Format("2006-01-02 15:04"), a.OS, a.Arch, a.Version)
		}
		state := "enabled"
		if !a.Enabled {
			state = "disabled"
		}
		limit := fmt.Sprintf("executors %d", a.Executors)
		if a.Executors == 0 {
			limit = "no limit"
		}
		say(stdout, "%s\t%s\t%s\tweight %d\t%s\t%s", a.Name, strings.Join(a.Labels, ","), limit, a.Weight, state, seen)
	}
	return nil
}

func findRunner(ctx context.Context, st *store.Store, name string) (*store.Runner, error) {
	a, err := st.Runner(ctx, name)
	if errors.Is(err, store.ErrNotFound) {
		return nil, fmt.Errorf("no runner called %s", name)
	}
	return a, err
}
