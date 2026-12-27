package materia

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"maps"
	"time"

	"charm.land/log/v2"
	"github.com/BurntSushi/toml"
	"primamateria.systems/materia/pkg/source"
)

const holdFile = "held-revision.toml"

// revisionHold keeps a rolled back revision from being applied again right away
type revisionHold struct {
	// Revisions are the source revisions that were rolled back, Applied the ones to stay on
	Revisions map[string]string `toml:"revisions"`
	Applied   map[string]string `toml:"applied"`
	Attempts  int               `toml:"attempts"`
	HeldSince time.Time         `toml:"held_since"`
	NextRetry time.Time         `toml:"next_retry"`
	Reason    string            `toml:"reason"`
	// StayFailures counts the syncs in a row that could not get back to Applied
	StayFailures int       `toml:"stay_failures,omitempty"`
	FailingSince time.Time `toml:"failing_since"`
}

// a failure to stay on the applied revision is taken as permanent once it has happened this often, over this long
const (
	stayAttempts = 3
	stayPatience = 15 * time.Minute
)

// holdDelay doubles from an hour up to a day, so that a transient cause does not pin the host for good
func holdDelay(attempts int) time.Duration {
	return min(time.Hour<<min(max(attempts-1, 0), 5), 24*time.Hour)
}

// Revisions returns what every source is at since the last sync
func (m *Materia) Revisions(ctx context.Context) map[string]string {
	reports := m.Source.Report(ctx)
	result := make(map[string]string, len(reports))
	for source, report := range reports {
		result[source] = report.NewRevision
	}
	return result
}

// loadHold returns nil if no revision is held, or the file is damaged
func (m *Materia) loadHold(ctx context.Context) (*revisionHold, error) {
	exists, err := m.Output.Exists(ctx, holdFile)
	if err != nil || !exists {
		return nil, err
	}
	data, err := m.Output.Get(ctx, holdFile)
	if err != nil {
		return nil, err
	}
	var hold revisionHold
	if _, err := toml.Decode(string(data), &hold); err != nil {
		log.Warn("ignoring corrupt revision hold", "file", holdFile, "error", err)
		return nil, nil
	}
	return &hold, nil
}

// HoldRevision remembers that the revisions were rolled back to the applied ones
func (m *Materia) HoldRevision(ctx context.Context, revisions, applied map[string]string, reason error) error {
	previous, err := m.loadHold(ctx)
	if err != nil {
		return err
	}
	now := time.Now()
	hold := revisionHold{Revisions: revisions, Applied: applied, HeldSince: now, Reason: reason.Error()}
	if previous != nil && maps.Equal(previous.Revisions, revisions) {
		hold.Attempts, hold.HeldSince = previous.Attempts, previous.HeldSince
	}
	hold.Attempts++
	hold.NextRetry = now.Add(holdDelay(hold.Attempts))
	log.Warn("holding back rolled back revision", "revision", revisions, "attempts", hold.Attempts, "next_retry", hold.NextRetry.Format(time.RFC3339))
	return m.saveHold(ctx, hold)
}

func (m *Materia) saveHold(ctx context.Context, hold revisionHold) error {
	content := bytes.NewBuffer([]byte{})
	if err := toml.NewEncoder(content).Encode(hold); err != nil {
		return err
	}
	return m.Output.Install(ctx, holdFile, content.Bytes())
}

// ApplyHold moves freshly synced sources back to the applied revisions while they still point at a held one.
// If that can't be done the current revisions are used, as managing the host comes first.
func (m *Materia) ApplyHold(ctx context.Context, opts *source.SyncOpts) error {
	if !m.Rollback {
		return nil
	}
	hold, err := m.loadHold(ctx)
	if err != nil || hold == nil {
		return err
	}
	// without a sync there are no revisions, and the cache is still where the rollback left it
	current := m.Revisions(ctx)
	if len(current) == 0 {
		return nil
	}
	if !maps.Equal(current, hold.Revisions) {
		log.Info("new revision, releasing the held one", "held", hold.Revisions)
		return m.Output.Remove(ctx, holdFile)
	}
	if !time.Now().Before(hold.NextRetry) {
		log.Info("retrying rolled back revision", "revision", hold.Revisions, "attempts", hold.Attempts)
		return nil
	}
	log.Warn("not applying rolled back revision, run `materia retry` to force it", "held", hold.Revisions, "staying_on", hold.Applied,
		"reason", hold.Reason, "attempts", hold.Attempts, "next_retry", hold.NextRetry.Format(time.RFC3339))
	if err := m.stayOn(ctx, hold.Applied); err != nil {
		return m.giveUpStaying(ctx, opts, *hold, err)
	}
	if hold.StayFailures == 0 {
		return nil
	}
	hold.StayFailures, hold.FailingSince = 0, time.Time{}
	return m.saveHold(ctx, *hold)
}

// giveUpStaying fails the sync, so that a passing error does not get the held revision applied. An error that
// stays must not stop the management of the host, so the current revision is used in the end.
func (m *Materia) giveUpStaying(ctx context.Context, opts *source.SyncOpts, hold revisionHold, cause error) error {
	hold.StayFailures++
	if hold.FailingSince.IsZero() {
		hold.FailingSince = time.Now()
	}
	if err := m.saveHold(ctx, hold); err != nil {
		return errors.Join(cause, err)
	}
	if hold.StayFailures < stayAttempts || time.Since(hold.FailingSince) < stayPatience {
		return fmt.Errorf("unable to stay on the applied revision, trying again on the next run: %w", cause)
	}
	log.Error("unable to stay on the applied revision, using the current one although it was rolled back before", "held", hold.Revisions, "wanted", hold.Applied, "failing_since", hold.FailingSince.Format(time.RFC3339), "error", cause)
	return m.Sync(ctx, opts, false)
}

func (m *Materia) stayOn(ctx context.Context, applied map[string]string) error {
	if err := m.Source.Rollback(ctx, applied); err != nil {
		return err
	}
	return m.Sync(ctx, nil, true)
}

// ReleaseHold forgets a held revision once it has been applied after all
func (m *Materia) ReleaseHold(ctx context.Context) error {
	hold, err := m.loadHold(ctx)
	if err != nil || hold == nil || !maps.Equal(m.Revisions(ctx), hold.Revisions) {
		return err
	}
	// something of it has not been seen working yet
	pending, err := m.loadPendingServices(ctx)
	if err != nil || len(pending.entries) > 0 {
		return err
	}
	return m.Output.Remove(ctx, holdFile)
}

// ForceRetry makes the next run apply a held revision and retry pending service actions without waiting
func (m *Materia) ForceRetry(ctx context.Context) (err error) {
	if err := m.lock(ctx); err != nil {
		return err
	}
	defer m.unlock()
	exists, err := m.Output.Exists(ctx, holdFile)
	if err != nil {
		return err
	}
	if exists {
		err = m.Output.Remove(ctx, holdFile)
	}
	pending, perr := m.loadPendingServices(ctx)
	if perr != nil {
		return errors.Join(err, perr)
	}
	for service, entry := range pending.entries {
		entry.NextAttempt = time.Time{}
		pending.entries[service] = entry
	}
	return errors.Join(err, pending.save(ctx))
}
