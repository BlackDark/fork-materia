package executor

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"charm.land/log/v2"
	"primamateria.systems/materia/pkg/actions"
	"primamateria.systems/materia/pkg/components"
	"primamateria.systems/materia/pkg/plan"
)

// ImagePullError is why a service was not touched
type ImagePullError struct {
	Err error
	// HeldBack is set if the files of the component were not written either
	HeldBack bool
}

func (e *ImagePullError) Error() string {
	if e.HeldBack {
		return fmt.Sprintf("component left unchanged: %v", e.Err)
	}
	return e.Err.Error()
}

func (e *ImagePullError) Unwrap() error {
	return e.Err
}

// ServiceTracker is told about service actions so unfinished ones can be retried
type ServiceTracker interface {
	ServiceAttempted(context.Context, actions.Action)
	ServiceSucceeded(context.Context, actions.Action)
	ServiceFailed(context.Context, actions.Action, error)
	// ServiceHeld is told about a service action that was skipped because its component is held back
	ServiceHeld(context.Context, actions.Action)
	// ServiceUnsettled is told about a service that came up and did not stay up
	ServiceUnsettled(context.Context, actions.Action)
}

type ServiceActionError struct {
	Service string
	Action  actions.ActionType
	Err     error
}

func (e *ServiceActionError) Error() string {
	return fmt.Sprintf("%v of %v failed: %v", strings.ToLower(e.Action.String()), e.Service, e.Err)
}

func (e *ServiceActionError) Unwrap() error {
	return e.Err
}

func isServiceStep(a actions.Action) bool {
	return a.Todo.IsServiceAction() && a.Target.Kind != components.ResourceTypeHost
}

func startsContainers(a actions.Action) bool {
	return isServiceStep(a) && (a.Todo == actions.ActionStart || a.Todo == actions.ActionRestart)
}

// pullImages fetches the images of every service about to be (re)started, keyed by the services that can't get theirs
func (e *Executor) pullImages(ctx context.Context, p *plan.Plan) map[string]error {
	failed := make(map[string]error)
	results := make(map[string]error)
	for _, step := range p.Steps() {
		if !startsContainers(step) {
			continue
		}
		service := step.Target.Service()
		for _, pull := range p.ImagePulls(service) {
			key := fmt.Sprintf("%+v", pull)
			err, done := results[key]
			if !done {
				log.Debug("pulling image", "service", service, "image", pull.Image)
				err = e.host.PullImage(ctx, pull)
				results[key] = err
			}
			if err != nil {
				failed[service] = errors.Join(failed[service], err)
			}
		}
	}
	return failed
}

// heldBack returns the components that are left as they are because an image of theirs can't be pulled:
// their new files would take effect at the next boot, and a stopped service could not be started again
func heldBack(p *plan.Plan, pullErrors map[string]error) map[string]bool {
	steps := p.Steps()
	missing := make(map[string]bool)
	for _, step := range steps {
		if startsContainers(step) && pullErrors[step.Target.Service()] != nil {
			missing[step.Parent] = true
		}
	}
	held := make(map[string]bool)
	for _, step := range steps {
		stopsMissing := isServiceStep(step) && step.Todo == actions.ActionStop && pullErrors[step.Target.Service()] != nil
		if missing[step.Parent] && (!isServiceStep(step) || stopsMissing) {
			held[step.Parent] = true
		}
	}
	return held
}
