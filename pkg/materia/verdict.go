package materia

import (
	"errors"

	"primamateria.systems/materia/pkg/executor"
	"primamateria.systems/materia/pkg/plan"
)

// verdict is what an execution means for the source revision it ran
type verdict struct {
	// applied revisions are safe to roll back to
	applied bool
	// rollback is the failure that rolling back would undo, if any
	rollback error
}

// history is what earlier runs left behind about the services
type history struct {
	failedBefore map[string]bool
	// unapplied services have files that no applied revision contains
	unapplied map[string]bool
	// outstanding is set if any action is still pending
	outstanding bool
	// behind reports whether the sources are at another revision than the applied one
	behind func() bool
}

type serviceFailure struct {
	service, component string
	// unhealthy is set for the failures a rollback is for
	unhealthy error
}

// judge sorts the failures by whether this run changed the component they are in. A rollback can't fix
// a component it doesn't change, and would take the successful changes of the others with it.
func judge(p *plan.Plan, err error, past history) verdict {
	components := make(map[string]string)
	for _, step := range p.Steps() {
		if step.Todo.IsServiceAction() {
			components[step.Target.Service()] = step.Parent
		}
	}
	failures, held, fatal := sortFailures(err, components)
	changed := make(map[string]bool)
	for _, step := range p.Steps() {
		if !held[step.Parent] && p.Fingerprint(step.Parent) != "" {
			changed[step.Parent] = true
		}
	}
	result := verdict{applied: !fatal && (len(changed) > 0 || err == nil && !p.Deferred() && !past.outstanding)}
	for _, f := range failures {
		if changed[f.component] {
			result.applied = false
		}
		if f.unhealthy == nil {
			continue
		}
		// without any change, a failure seen for the first time may stem from an interrupted update
		firstSeen := len(changed) == 0 && !past.failedBefore[f.service]
		if changed[f.component] || firstSeen || past.unapplied[f.service] && past.behind() {
			result.rollback = f.unhealthy
		}
	}
	return result
}

// sortFailures splits an execution error into service failures and the held back components.
// fatal is set if the execution did not get through its steps.
func sortFailures(err error, components map[string]string) (failures []serviceFailure, held map[string]bool, fatal bool) {
	held = make(map[string]bool)
	var visit func(error)
	visit = func(err error) {
		switch e := err.(type) { //nolint:errorlint // every branch of a joined error matters, not the first match
		case nil:
		case interface{ Unwrap() []error }:
			for _, inner := range e.Unwrap() {
				visit(inner)
			}
		case *executor.ServiceActionError:
			f := serviceFailure{service: e.Service, component: e.Component}
			if unhealthy, ok := errors.AsType[*executor.ServiceUnhealthyError](e); ok {
				f.unhealthy = unhealthy
			}
			if pull, ok := errors.AsType[*executor.ImagePullError](e); ok && pull.HeldBack {
				held[e.Component] = true
			}
			failures = append(failures, f)
		case *executor.FinalStateUnhealthyError:
			for _, service := range e.Failed {
				failures = append(failures, serviceFailure{service: service, component: components[service], unhealthy: e})
			}
		default:
			fatal = true
		}
	}
	visit(err)
	return failures, held, fatal
}
