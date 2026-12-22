package collect

import (
	"context"
	"time"

	"github.com/xphox2/orca-mission-control/internal/editorlock"
	"github.com/xphox2/orca-mission-control/internal/model"
)

// locksName is the source name the store records this collector under.
const locksName = "locks"

// Locks reads the two lock files the `mc lock` commands write: the
// interactive Unreal editor and the headless commandlet runs. It is
// strictly read-only: it never creates the locks directory nor the .lock
// files, so a dashboard that only watches cannot change them.
type Locks struct{}

// NewLocks returns the locks collector. The locks belong to the machine, not
// to a checkout, so it needs nothing from the Config.
func NewLocks(Config) Collector        { return &Locks{} }
func (*Locks) Name() string            { return locksName }
func (*Locks) Interval() time.Duration { return 2 * time.Second }

// Collect reads both locks at the current time and returns them as a
// LocksView: a free or expired lock is nil, a missing locks directory is
// not an error (both locks are free). A corrupt lock file is an error
// naming the file, and no partial view is returned: an unknown lock must
// never read as free. The source then shows stale and says why.
func (l *Locks) Collect(ctx context.Context) (model.Patch, error) {
	p := model.Patch{Source: locksName}
	if err := ctx.Err(); err != nil {
		return p, err
	}
	dir, err := editorlock.DefaultDir()
	if err != nil {
		return p, err
	}
	now := time.Now().UTC()

	view := model.LocksView{}
	var firstErr error
	for _, name := range []string{model.LockEditor, model.LockCommandlet} {
		st, err := editorlock.Read(dir, name, now)
		if err != nil {
			if firstErr == nil {
				firstErr = err
			}
			continue
		}
		if st == nil {
			continue // free or expired
		}
		if name == model.LockEditor {
			view.Editor = st.View()
		} else {
			view.Commandlet = st.View()
		}
	}
	if firstErr != nil {
		return p, firstErr
	}
	p.Locks = &view
	return p, nil
}
