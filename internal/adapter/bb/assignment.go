package bb

import (
	"context"
	"github.com/looptender/looptender/internal/decide"
)

func (a *Adapter) AssignmentChildren(ctx context.Context) *decide.DirectChildren {
	a.childWork(ctx)
	return a.directChildren
}
