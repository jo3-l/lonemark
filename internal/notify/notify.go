// Package notify tells the student when an assignment's grading results are
// returned. It supports desktop notifications (macOS and Linux) and phone
// notifications through ntfy.
package notify

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"log"
	"slices"
	"time"

	"github.com/jo3-l/lonemark/internal/config"
	"github.com/jo3-l/lonemark/internal/db"
)

// runInterval is how long the notifier waits between passes.
const runInterval = time.Minute

// maxLateness is how long after the scheduled return time a channel still
// sends a notification. Past it, the channel gives up on the assignment. This
// also keeps a channel that was just turned on from announcing old results.
const maxLateness = 24 * time.Hour

// ResultsNotifier tells the student when an assignment's results are returned,
// once on each channel, keeping its progress in the database.
type ResultsNotifier struct {
	db       *db.DB
	log      *log.Logger
	channels []notifChannel // the ones turned on

	Now func() time.Time // overridable for tests
}

// notifChannel is one way of notifying the student.
type notifChannel interface {
	Name() string // as stored in the database
	Send(ctx context.Context, title, message string) error
}

// NewResultsNotifier returns a notifier for the results in d that uses the
// channels that cfg turns on.
func NewResultsNotifier(d *db.DB, cfg config.NotifyConfig, logger *log.Logger) *ResultsNotifier {
	var channels []notifChannel
	if cfg.Desktop {
		desktop, err := newDesktopChannel()
		if err != nil {
			logger.Printf("notify: %v", err)
		} else {
			channels = append(channels, desktop)
		}
	}
	if cfg.NtfyTopic != "" {
		channels = append(channels, newNtfyChannel(cfg.NtfyServer, cfg.NtfyTopic))
	}
	return &ResultsNotifier{db: d, log: logger, channels: channels, Now: time.Now}
}

// Run sends notifications for returned results until ctx is done, on an
// interval.
func (n *ResultsNotifier) Run(ctx context.Context) {
	for {
		n.NotifyReturned(ctx)
		select {
		case <-ctx.Done():
			return
		case <-time.After(runInterval):
		}
	}
}

// NotifyReturned sends the notifications that are due for every assignment
// whose results are returned. Errors are logged, and the next call tries again.
func (n *ResultsNotifier) NotifyReturned(ctx context.Context) {
	assignments, err := n.db.AllAssignments()
	if err != nil {
		n.log.Printf("notify: %v (will retry)", err)
		return
	}
	for _, a := range assignments {
		if ctx.Err() != nil {
			return
		}
		if err := n.notifyIfReturned(ctx, a); err != nil {
			n.log.Printf("notify: %s: %v (will retry)", a.Key(), err)
		}
	}
}

// notifyIfReturned announces the results of an assignment's latest submission on
// each channel that hasn't handled them yet, if they are returned.
func (n *ResultsNotifier) notifyIfReturned(ctx context.Context, a *db.Assignment) error {
	submission, err := n.db.LatestSubmission(a.Key())
	if err != nil {
		return err
	}
	if submission == nil {
		return nil
	}
	st, err := n.db.GradingState(submission.ID)
	if err != nil {
		return err
	}
	now := n.Now()
	if st == nil || !st.ResultsVisibleAt(now) {
		return nil
	}
	done, err := n.db.NotifiedChannels(submission.ID)
	if err != nil {
		return err
	}

	// Channels send nothing for results returned more than maxLateness ago.
	silent := now.Sub(st.ScheduledReturnAt) > maxLateness
	var errs []error
	for _, c := range n.channels {
		if slices.Contains(done, c.Name()) {
			continue
		}
		if !silent {
			if err := c.Send(ctx, "lonemark", returnedMessage(a)); err != nil {
				errs = append(errs, fmt.Errorf("%s notification: %w", c.Name(), err))
				continue
			}
			n.log.Printf("notify: %s: sent %s notification", a.Key(), c.Name())
		}
		errs = append(errs, n.db.MarkNotified(submission.ID, c.Name()))
	}
	return errors.Join(errs...)
}

// returnedMessage says that an assignment's results are back, without the
// score.
func returnedMessage(a *db.Assignment) string {
	name := a.ShortName()
	if a.Course.ID != db.AdhocID {
		name = cmp.Or(a.Course.Code, a.Course.Name) + " " + name
	}
	return "Results are back for " + name + "."
}
