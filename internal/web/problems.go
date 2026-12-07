package web

import (
	"context"
	"encoding/json"
	"io"
	"os"

	"github.com/ndthuan/kipp/internal/config"
	"github.com/ndthuan/kipp/internal/dispatch"
	"github.com/ndthuan/kipp/internal/store"
)

const maxProblemsFile = 64 << 10

func (s *Site) problemRules(ctx context.Context, u *store.User, id int64, stage string) string {
	p, _, err := s.api.Service().LogPath(ctx, u, id, stage)
	if err != nil {
		return ""
	}
	f, err := dispatch.OpenLog(p+config.ProblemsSuffix, os.O_RDONLY)
	if err != nil {
		return ""
	}
	defer func() { _ = f.Close() }()
	var rules config.StageProblems
	if err := json.NewDecoder(io.LimitReader(f, maxProblemsFile)).Decode(&rules); err != nil {
		return ""
	}
	data, err := json.Marshal(rules)
	if err != nil {
		return ""
	}
	return string(data)
}
