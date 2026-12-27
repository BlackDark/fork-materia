package materia

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"maps"
	"slices"
	"time"

	"charm.land/log/v2"
	"github.com/BurntSushi/toml"
	"primamateria.systems/materia/pkg/actions"
	"primamateria.systems/materia/pkg/executor"
	"primamateria.systems/materia/pkg/plan"
	"primamateria.systems/materia/pkg/planner"
	"primamateria.systems/materia/pkg/services"
)

const pendingServicesFile = "pending-services.toml"

// pendingServices keeps the unfinished service actions on disk, keyed by service
type pendingServices struct {
	m       *Materia
	entries map[string]plan.PendingService
	// unrecorded holds the services that had no unfinished action before this run
	unrecorded map[string]bool
}

type pendingDocument struct {
	Services []plan.PendingService `toml:"services"`
}

// loadPendingServices never fails on a damaged file, that would block every later update
func (m *Materia) loadPendingServices(ctx context.Context) (*pendingServices, error) {
	result := &pendingServices{m: m, entries: make(map[string]plan.PendingService), unrecorded: make(map[string]bool)}
	exists, err := m.Output.Exists(ctx, pendingServicesFile)
	if err != nil || !exists {
		return result, err
	}
	data, err := m.Output.Get(ctx, pendingServicesFile)
	if err != nil {
		return nil, err
	}
	var doc pendingDocument
	if _, err := toml.Decode(string(data), &doc); err != nil {
		log.Warn("ignoring corrupt pending service actions, check that all services run their current version", "file", pendingServicesFile, "error", err)
		return result, nil
	}
	for _, entry := range doc.Services {
		result.entries[entry.Service] = entry
	}
	return result, nil
}

func (s *pendingServices) list() []plan.PendingService {
	result := make([]plan.PendingService, 0, len(s.entries))
	for _, service := range slices.Sorted(maps.Keys(s.entries)) {
		result = append(result, s.entries[service])
	}
	return result
}

// unapplied returns the services whose files are not part of an applied revision
func (s *pendingServices) unapplied() map[string]bool {
	result := make(map[string]bool)
	for service, entry := range s.entries {
		result[service] = entry.Unapplied
	}
	return result
}

func (s *pendingServices) markApplied(ctx context.Context) {
	for service, entry := range s.entries {
		entry.Unapplied = false
		s.entries[service] = entry
	}
	s.update(ctx)
}

// failed returns the services whose action has already failed
func (s *pendingServices) failed() map[string]bool {
	result := make(map[string]bool)
	for service, entry := range s.entries {
		result[service] = entry.Attempts > 0
	}
	return result
}

func (s *pendingServices) save(ctx context.Context) error {
	if len(s.entries) == 0 {
		return s.m.Output.Remove(ctx, pendingServicesFile)
	}
	content := bytes.NewBuffer([]byte{})
	if err := toml.NewEncoder(content).Encode(pendingDocument{s.list()}); err != nil {
		return err
	}
	return s.m.Output.Install(ctx, pendingServicesFile, content.Bytes())
}

// update saves after execution started, where a failed write only costs a repeated action
func (s *pendingServices) update(ctx context.Context) {
	if err := s.save(context.WithoutCancel(ctx)); err != nil {
		log.Warn("unable to save pending service actions", "error", err)
	}
}

func (s *pendingServices) ServiceAttempted(ctx context.Context, a actions.Action) {
	record, ok := planner.PendingFromAction(a)
	if !ok {
		return
	}
	entry, ok := s.entries[record.Service]
	if ok && entry.Action == record.Action {
		entry.AttemptedAt = time.Now()
		// recorded before the job runs, as materia can be stopped before it sees the service stay up
		if executor.NeedsSettling(a) && s.m.Config != nil && s.m.Config.ServicesConfig.Settle > 0 {
			entry.Unverified = true
		}
		s.entries[record.Service] = entry
		s.update(ctx)
	}
}

func (s *pendingServices) ServiceSucceeded(ctx context.Context, a actions.Action) {
	record, ok := planner.PendingFromAction(a)
	if !ok {
		return
	}
	// a stop that precedes a restart or start of the same service leaves that one pending
	if entry, ok := s.entries[record.Service]; ok && entry.Action == record.Action {
		delete(s.entries, record.Service)
		s.update(ctx)
	}
}

// ServiceFailed counts the failure and forgets the attempt if systemd never ran the job, such as on a
// failed dependency. After a timeout or a failed unit the job did run, or still does.
func (s *pendingServices) ServiceFailed(ctx context.Context, a actions.Action, err error) {
	if ctx.Err() != nil {
		return
	}
	record, ok := planner.PendingFromAction(a)
	if !ok {
		return
	}
	entry, ok := s.entries[record.Service]
	if !ok || entry.Action != record.Action {
		return
	}
	pullErr, notPulled := errors.AsType[*executor.ImagePullError](err)
	_, unhealthy := errors.AsType[*executor.ServiceUnhealthyError](err)
	switch {
	case notPulled:
		entry.BlocksComponent = pullErr.HeldBack
	case !unhealthy && !errors.Is(err, services.ErrOperationTimedOut):
		entry.AttemptedAt = time.Time{}
	}
	s.entries[record.Service] = countFailure(entry)
	s.update(ctx)
}

func countFailure(entry plan.PendingService) plan.PendingService {
	now := time.Now()
	entry.Attempts++
	if entry.FirstFailure.IsZero() {
		entry.FirstFailure = now
	}
	entry.NextAttempt = now.Add(retryDelay(entry.Attempts))
	log.Warn("service action is pending", "service", entry.Service, "action", entry.Action,
		"attempts", entry.Attempts, "first_failure", entry.FirstFailure.Format(time.RFC3339), "next_attempt", entry.NextAttempt.Format(time.RFC3339))
	return entry
}

// retryDelay lets the first retry happen on the next run, then doubles from five minutes up to an hour
func retryDelay(attempts int) time.Duration {
	if attempts < 2 {
		return 0
	}
	// the shift is bounded so that a long outage can't overflow it
	return min(5*time.Minute<<min(attempts-2, 4), time.Hour)
}

// ServiceHeld marks the entry so it is only retried together with the files of its component.
// An action left over from an earlier run stays on its own, as its files were written.
func (s *pendingServices) ServiceHeld(ctx context.Context, a actions.Action) {
	record, ok := planner.PendingFromAction(a)
	if !ok {
		return
	}
	if entry, ok := s.entries[record.Service]; ok && s.unrecorded[record.Service] {
		entry.HeldBack = true
		s.entries[record.Service] = entry
		s.update(ctx)
	}
}

// recordPendingServices persists what the plan is going to do to services before any of it happens
func (m *Materia) recordPendingServices(ctx context.Context, p *plan.Plan) (*pendingServices, error) {
	pending, err := m.loadPendingServices(ctx)
	if err != nil {
		return nil, fmt.Errorf("unable to load pending service actions: %w", err)
	}
	changed := false
	for _, service := range p.Settled() {
		if _, ok := pending.entries[service]; ok {
			delete(pending.entries, service)
			changed = true
		}
	}
	for _, step := range p.Steps() {
		if record, ok := planner.PendingFromAction(step); ok {
			// the last action of a service is the one that has to happen
			previous, known := pending.entries[record.Service]
			record.Unverified = previous.Unverified
			record.Content = p.Fingerprint(record.Component)
			record.Unapplied = previous.Unapplied || record.Content != ""
			// a change to the component is a new attempt at it
			if record.Content == "" || record.Content == previous.Content {
				record.Content = previous.Content
				record.Attempts, record.FirstFailure, record.NextAttempt = previous.Attempts, previous.FirstFailure, previous.NextAttempt
				if previous.Unverified {
					record.AttemptedAt = previous.AttemptedAt
				}
			}
			pending.unrecorded[record.Service] = !known || previous.HeldBack
			pending.entries[record.Service] = record
			changed = true
		}
	}
	if !changed {
		return pending, nil
	}
	if err := pending.save(ctx); err != nil {
		return nil, fmt.Errorf("unable to save pending service actions: %w", err)
	}
	return pending, nil
}

// SettlePendingServices drops pending entries an empty plan found obsolete, as such a plan is never executed
func (m *Materia) SettlePendingServices(ctx context.Context, p *plan.Plan) error {
	if err := m.lock(ctx); err != nil {
		return err
	}
	defer m.unlock()
	_, err := m.recordPendingServices(ctx, p)
	return err
}
