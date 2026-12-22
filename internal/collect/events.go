package collect

import (
	"context"
	"log"
	"sync"
	"time"

	"github.com/xphox2/orca-mission-control/internal/eventlog"
	"github.com/xphox2/orca-mission-control/internal/model"
)

// eventsName is the source name the store records this collector under.
const eventsName = "events"

// Events tails the event log.
//
// It remembers the byte offset it has read up to and returns whatever
// eventlog.ReadFrom reports as new, so the first run after a start hands the
// store the whole log — the store is in memory and is rebuilt from it — and
// later runs hand over only what was appended since. Malformed lines are
// skipped by ReadFrom and logged here; they never fail the run. The log is
// only read: this collector runs no command at all.
type Events struct {
	cfg    Config
	mu     sync.Mutex // guards offset; Collect may be called from one goroutine at a time
	offset int64
}

func NewEvents(cfg Config) *Events      { return &Events{cfg: cfg} }
func (*Events) Name() string            { return eventsName }
func (*Events) Interval() time.Duration { return time.Second }

// Collect returns the events appended since the previous run. The offset
// moves on only when the read succeeded, so a failed run is retried in full.
func (e *Events) Collect(ctx context.Context) (model.Patch, error) {
	patch := model.Patch{Source: eventsName}
	if err := ctx.Err(); err != nil {
		return patch, err
	}
	e.mu.Lock()
	defer e.mu.Unlock()

	events, next, skipped, err := eventlog.ReadFrom(e.cfg.EventsLog, e.offset)
	if err != nil {
		return patch, err
	}
	if skipped > 0 {
		log.Printf("mc: events: skipped %d malformed line(s) in %s up to offset %d", skipped, e.cfg.EventsLog, next)
	}
	e.offset = next
	patch.Events = events
	return patch, nil
}
