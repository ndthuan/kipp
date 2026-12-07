package jobstore

import (
	"context"
	"maps"
	"slices"

	"github.com/ndthuan/kipp/internal/config"
	"github.com/ndthuan/kipp/internal/store"
)

// Rename gives the job old the name name, if ifMatch names what serves.
// Its text is changed to say the new name and kept as a version of the
// new name, whose history the old versions join; r moves what the store
// and the data directory keep under the old name in the same transaction.
// In files mode the job file is renamed too; in store mode a job file of
// the old name stays, with a deletion kept over it.
func (j *Jobs) Rename(ctx context.Context, old, name, ifMatch string, who Who, r *store.Rename) (*store.JobVersion, error) {
	j.mu.Lock()
	defer j.mu.Unlock()
	if err := j.renamable(old, name, ifMatch); err != nil {
		return nil, err
	}
	text, err := config.WithName(j.snap.Texts[old], name)
	if err != nil {
		return nil, err
	}
	try := maps.Clone(j.served)
	delete(try, config.FileName(old))
	try[config.FileName(name)] = text
	snap, err := config.Check(try)
	if err != nil {
		return nil, err
	}
	if err := j.o.Policy.Run(ctx, try, PolicyChange{Job: name, Kind: ChangeRename, Author: who.Author}); err != nil {
		return nil, err
	}
	v := &store.JobVersion{Job: name, Text: string(text), Hash: snap.Hashes[name], Author: who.Author, How: store.HowRename, At: j.o.Now()}
	r.Old, r.New, r.At = old, name, v.At
	c, origins := j.renameChanges(r, v)
	disk := j.disk
	if j.o.Mode == Files {
		disk = j.renamedDisk(old, name, text, v.Hash)
		r.Files = j.withJobFile(old, name, text, r.Files)
	}
	if err := j.o.Store.ApplyJobChanges(ctx, c); err != nil {
		return nil, err
	}
	j.disk, j.served, j.snap, j.origins = disk, try, snap, origins
	j.conflicts = slices.DeleteFunc(slices.Clone(j.conflicts), func(c Conflict) bool { return c.Job == old || c.Job == name })
	j.o.Log.Info("job renamed through kipp", "job", name, "from", old, "version", v.ID, "by", who.Author)
	j.o.Publish(ctx, snap)
	return v, nil
}

func (j *Jobs) renamable(old, name, ifMatch string) error {
	if err := j.changeable(old, ifMatch); err != nil {
		return err
	}
	if err := j.editable(name); err != nil {
		return err
	}
	if _, ok := j.snap.Texts[name]; ok {
		return ErrExists
	}
	return j.diskUnchanged(name)
}

func (j *Jobs) renameChanges(r *store.Rename, v *store.JobVersion) (store.JobChanges, map[string]Origin) {
	old, name := r.Old, r.New
	c := store.JobChanges{Rename: r, Versions: []*store.JobVersion{v}}
	origins := maps.Clone(j.origins)
	delete(origins, old)
	file := lookup(j.disk, old)
	switch {
	case j.o.Mode == Files:
		c.Retire, c.Files = []string{old, name}, map[string]string{name: v.Hash, old: ""}
		origins[name] = FromFile
	case file == nil:
		c.Retire = []string{old}
		c.Edits = map[string]store.JobEdit{name: {Version: v}}
		origins[name] = FromStore
	default:
		gone := &store.JobVersion{Job: old, Deleted: true, Author: v.Author, How: store.HowRename, At: v.At}
		c.Versions = append(c.Versions, gone)
		c.Edits = map[string]store.JobEdit{name: {Version: v}, old: {Version: gone, Base: file.hash}}
		origins[name] = FromStore
	}
	return c, origins
}

func (j *Jobs) renamedDisk(old, name string, text []byte, hash string) map[string]diskJob {
	disk := maps.Clone(j.disk)
	delete(disk, old)
	disk[name] = diskJob{text: text, hash: hash}
	return disk
}

func (j *Jobs) withJobFile(old, name string, text []byte, then func(map[string]string) (func(), error)) func(map[string]string) (func(), error) {
	return func(moved map[string]string) (func(), error) {
		undoFile, err := j.moveJobFile(old, name, text)
		if err != nil {
			return nil, err
		}
		undo := func() {}
		if then != nil {
			if undo, err = then(moved); err != nil {
				undoFile()
				return nil, err
			}
		}
		return func() { undo(); undoFile() }, nil
	}
}

func (j *Jobs) moveJobFile(old, name string, text []byte) (func(), error) {
	if err := writeFile(j.o.Dir, config.FileName(name), text); err != nil {
		return nil, err
	}
	was := lookup(j.disk, old)
	if was == nil {
		return func() { j.undoFile(removeFile(j.o.Dir, config.FileName(name))) }, nil
	}
	if err := removeFile(j.o.Dir, config.FileName(old)); err != nil {
		j.undoFile(removeFile(j.o.Dir, config.FileName(name)))
		return nil, err
	}
	return func() {
		j.undoFile(writeFile(j.o.Dir, config.FileName(old), was.text))
		j.undoFile(removeFile(j.o.Dir, config.FileName(name)))
	}, nil
}

func (j *Jobs) undoFile(err error) {
	if err != nil {
		j.o.Log.Error("putting a job file back after a rename that did not commit", "err", err)
	}
}
