package executor

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"slices"
	"time"

	"primamateria.systems/materia/pkg/actions"
	"primamateria.systems/materia/pkg/services"
)

// settleWatch is a service that has to stay up until the settle window closes
type settleWatch struct {
	action actions.Action
	// restarts is the NRestarts count the unit may have without having crashed
	restarts int
}

// needsSettling reports whether the action brings up a service that is expected to keep running
func needsSettling(a actions.Action) bool {
	if !startsContainers(a) {
		return false
	}
	until, ok := a.GetServiceUntilState()
	return !ok || services.ServiceState(until) == services.StateActive
}

// restarts reads how often systemd has restarted the unit, zero if it can't tell
func (e *Executor) restarts(ctx context.Context, service string) int {
	serv, err := e.host.GetService(ctx, service)
	if err != nil {
		return 0
	}
	return serv.NRestarts
}

// restartBaseline is the NRestarts count the unit may have after a job without having crashed since.
// Most jobs reset the count, but a start of a unit that is up or waiting for an automatic restart keeps it,
// and in the latter case even adds to it.
func (e *Executor) restartBaseline(ctx context.Context, service string, before int) (int, error) {
	recovered := e.recovered[service]
	if before == 0 && !recovered {
		return 0, nil
	}
	serv, err := e.host.GetService(ctx, service)
	if err != nil {
		return 0, fmt.Errorf("unable to get service %v after its job: %w", service, err)
	}
	if recovered || serv.NRestarts >= before {
		return serv.NRestarts, nil
	}
	return 0, nil
}

// unsettled waits for the settle window to close and returns the watched services that did not stay up
func (e *Executor) unsettled(ctx context.Context, watched map[string]settleWatch, since time.Time) (map[string]error, error) {
	select {
	case <-ctx.Done():
		return nil, fmt.Errorf("interrupted while waiting for services to settle: %w", ctx.Err())
	case <-time.After(time.Until(since.Add(e.settle))):
	}
	failed := make(map[string]error)
	for _, name := range slices.Sorted(maps.Keys(watched)) {
		serv, err := e.host.GetService(ctx, name)
		if err != nil {
			if !errors.Is(err, services.ErrServiceNotFound) {
				return nil, fmt.Errorf("unable to get service %v after settling: %w", name, err)
			}
			failed[name] = &ServiceUnhealthyError{name, err}
			continue
		}
		if serv.Type == "oneshot" {
			continue
		}
		if serv.NRestarts > watched[name].restarts {
			failed[name] = &ServiceUnhealthyError{name, fmt.Errorf("restarted by systemd %v times within %v", serv.NRestarts-watched[name].restarts, e.settle)}
		} else if serv.State != services.StateActive && serv.State != services.StateReloading {
			failed[name] = &ServiceUnhealthyError{name, fmt.Errorf("is %v %v after it started", serv.State, e.settle)}
		}
	}
	return failed, nil
}
