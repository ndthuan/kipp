package retain

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/ndthuan/kipp/internal/config"
	"github.com/ndthuan/kipp/internal/store"
)

func applyTags(ctx context.Context, st *store.Store, name string, k *config.TagKeep, logsDir string, now time.Time) (int, error) {
	if err := singleElement(name); err != nil {
		return 0, err
	}
	if _, err := st.UnkeepBuildsBy(ctx, name, store.KeptByKipp); err != nil {
		return 0, err
	}
	var errs []error
	if k.ArtifactsDays != nil {
		errs = append(errs, tagArtifacts(ctx, st, name, k.Builds, *k.ArtifactsDays, ArtifactsDir(logsDir), now))
	}
	if k.Days == nil {
		return 0, errors.Join(errs...)
	}
	ids, err := st.BuildsBeyond(ctx, name, k.Builds, now.AddDate(0, 0, -*k.Days))
	if err != nil {
		return 0, errors.Join(append(errs, err)...)
	}
	n, err := removeAll(ctx, st, name, logsDir, ids)
	return n, errors.Join(append(errs, err)...)
}

func tagArtifacts(ctx context.Context, st *store.Store, name string, keepBuilds, days int, arts string, now time.Time) error {
	builds, err := st.ArtifactsBeyond(ctx, name, keepBuilds, now.AddDate(0, 0, -days))
	if err != nil {
		return err
	}
	for _, b := range builds {
		if err := removeArtifacts(arts, &store.Build{Job: b.Job, Number: b.Number}); err != nil {
			return fmt.Errorf("retain: artifacts of %s #%d: %w", b.Job, b.Number, err)
		}
		if err := st.DeleteArtifacts(ctx, b.ID); err != nil {
			return err
		}
		err := st.AppendAudit(ctx, store.Audit{At: now, Actor: store.KeptByKipp, Action: "artifacts.remove",
			Target: fmt.Sprintf("%s #%d", b.Job, b.Number), Detail: fmt.Sprintf("%d bytes, a tag's build older than tags.keep.artifacts_days of %d and not one of the newest %d", b.Size, days, keepBuilds)})
		if err != nil {
			return err
		}
	}
	return nil
}
