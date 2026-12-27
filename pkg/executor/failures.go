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

// ServiceTracker is told about service actions so unfinished ones can be retried
type ServiceTracker interface {
	ServiceAttempted(context.Context, actions.Action)
	ServiceSucceeded(context.Context, actions.Action)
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

// ImagePullError means a service was left alone because its new image couldn't be fetched
type ImagePullError struct {
	Err error
}

func (e *ImagePullError) Error() string {
	return e.Err.Error()
}

func (e *ImagePullError) Unwrap() error {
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
				failed[service] = errors.Join(failed[service], &ImagePullError{err})
			}
		}
	}
	return failed
}

// stopsFailedPull guards against stopping a service that can't be started again
func stopsFailedPull(p *plan.Plan, pullErrors map[string]error) error {
	for _, step := range p.Steps() {
		if !isServiceStep(step) || step.Todo != actions.ActionStop {
			continue
		}
		service := step.Target.Service()
		if err := pullErrors[service]; err != nil {
			return &ServiceActionError{Service: service, Action: step.Todo, Err: fmt.Errorf("not stopping it: %w", err)}
		}
	}
	return nil
}
