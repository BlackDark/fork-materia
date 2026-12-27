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

type serviceFailure struct {
	service, component string
	// unhealthy is set for the failures a rollback is for
	unhealthy error
}

// judge sorts the failures by whether this run changed the component they are in. A rollback can't fix
// a component it doesn't change, and would take the successful changes of the others with it.
func judge(p *plan.Plan, err error, failedBefore map[string]bool, outstanding bool) verdict {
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
	result := verdict{applied: !fatal && (len(changed) > 0 || err == nil && !p.Deferred() && !outstanding)}
	for _, f := range failures {
		if changed[f.component] {
			result.applied = false
		}
		// without any change, a failure seen for the first time may stem from an interrupted update
		if f.unhealthy != nil && (changed[f.component] || len(changed) == 0 && !failedBefore[f.service]) {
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
			for service, state := range e.Actual {
				if state != e.Expected[service] {
					failures = append(failures, serviceFailure{service: service, component: components[service], unhealthy: e})
				}
			}
		default:
			fatal = true
		}
	}
	visit(err)
	return failures, held, fatal
}
