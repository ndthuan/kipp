package api

import (
	"context"
	"fmt"

	"github.com/ndthuan/kipp/internal/enginepool"
)

func (s *Service) heldByNoEngine(ctx context.Context, secret string) error {
	holds, err := enginepool.Holds(ctx, s.deps.Store, secret)
	if err == nil {
		err = enginepool.CheckFree(holds, secret)
	}
	if err != nil {
		return fmt.Errorf("%w: %w", ErrConflict, err)
	}
	return nil
}

func (s *Service) fitsItsEngines(ctx context.Context, in SecretInput) error {
	holds, err := enginepool.Holds(ctx, s.deps.Store, in.Name)
	if err != nil {
		return err
	}
	if err := enginepool.CheckHeld(holds, in.Name, in.Kind, in.Data); err != nil {
		return fmt.Errorf("%w: %w", ErrBadInput, err)
	}
	return nil
}
