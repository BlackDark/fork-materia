package executor

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"slices"
	"sync"
	"time"

	"charm.land/log/v2"
	"primamateria.systems/materia/pkg/actions"
	"primamateria.systems/materia/pkg/plan"
	"primamateria.systems/materia/pkg/services"
)

type FinalStateUnhealthyError struct {
	Expected services.ServicesSlice
	Actual   services.ServicesSlice
	// Failed names the services that did not pass, which can read as expected again by the time of Actual
	Failed []string
}

func (e *FinalStateUnhealthyError) Error() string {
	return fmt.Sprintf("Execute in unhealthy state: Expected %v, Actual%v", e.Expected, e.Actual)
}

type serviceComparison struct {
	service  string
	expected services.ServiceState
	timeout  int
}

type Executor struct {
	ExecutorConfig
	// OnStep is called before every step, if set. done is the number of steps already completed.
	OnStep func(done, total int, next actions.Action)
	// Tracker is told about service actions, if set
	Tracker ServiceTracker

	host           Host
	defaultTimeout int
	gracePeriod    time.Duration
	// settle is how long started services have to stay up, zero to not check
	settle time.Duration
	// recovered holds the services that only came up within the grace period
	recovered            map[string]bool
	recoveryPollInterval time.Duration
}

func NewExecutor(conf ExecutorConfig, host Host, timeout, gracePeriod, settle int) *Executor {
	return &Executor{
		ExecutorConfig: conf,
		host:           host,
		defaultTimeout: timeout,
		gracePeriod:    time.Duration(gracePeriod) * time.Second,
		settle:         time.Duration(settle) * time.Second,
	}
}

func (e *Executor) Execute(ctx context.Context, plan *plan.Plan) (int, error) {
	if plan.Empty() {
		return -1, nil
	}
	lastAction := make(map[string]actions.Action)
	expectedServices := make(services.ServicesSlice)
	steps := 0
	pullErrors := e.pullImages(ctx, plan)
	held := heldBack(plan, pullErrors)
	// a failed service action doesn't keep the others from running, so they are collected
	var failures []error
	stopFailed := false
	watched := make(map[string]settleWatch)
	var lastServiceAction time.Time
	e.recovered = make(map[string]bool)
	// cleanups come last and wait until the services have been checked, so that a failing one can't skip that
	all := plan.Steps()
	cut := len(all)
	for cut > 0 && all[cut-1].Todo == actions.ActionCleanup {
		cut--
	}
	// Execute actions
	for _, v := range all[:cut] {
		// files and volumes must not change underneath a service that didn't stop
		if stopFailed && !isServiceStep(v) {
			failures = append(failures, errors.New("not changing any more files after a failed stop"))
			break
		}
		if held[v.Parent] {
			if !isServiceStep(v) {
				continue
			}
			if e.Tracker != nil {
				e.Tracker.ServiceHeld(ctx, v)
			}
			if pullErr := pullErrors[v.Target.Service()]; pullErr != nil {
				err := &ImagePullError{Err: pullErr, HeldBack: true}
				log.Warn("leaving component unchanged", "component", v.Parent, "service", v.Target.Service(), "error", pullErr)
				if e.Tracker != nil {
					e.Tracker.ServiceFailed(ctx, v, err)
				}
				failures = append(failures, &ServiceActionError{Service: v.Target.Service(), Component: v.Parent, Action: v.Todo, Err: err})
			}
			continue
		}
		if e.Verbose {
			log.Infof("%v. %v", steps+1, v.Pretty())
		}
		if e.OnStep != nil {
			e.OnStep(steps, plan.Size(), v)
		}
		var err error
		restartsBefore := 0
		watch := e.settle > 0 && NeedsSettling(v)
		if pullErr := pullErrors[v.Target.Service()]; pullErr != nil && startsContainers(v) {
			err = &ImagePullError{Err: pullErr}
		}
		if err == nil {
			if e.Tracker != nil && isServiceStep(v) {
				e.Tracker.ServiceAttempted(ctx, v)
			}
			if watch {
				restartsBefore = e.restarts(ctx, v.Target.Service())
			}
			err = e.executeAction(ctx, v)
			if isServiceStep(v) {
				lastServiceAction = time.Now()
			}
		}
		if err != nil {
			if !isServiceStep(v) {
				return steps, errors.Join(append(failures, err)...)
			}
			if e.Tracker != nil {
				e.Tracker.ServiceFailed(ctx, v, err)
			}
			log.Warn("service action failed", "service", v.Target.Service(), "action", v.Todo, "error", err)
			failures = append(failures, &ServiceActionError{Service: v.Target.Service(), Component: v.Parent, Action: v.Todo, Err: err})
			delete(lastAction, v.Target.Service())
			stopFailed = stopFailed || v.Todo == actions.ActionStop
			if ctx.Err() != nil {
				break
			}
			continue
		}
		if isServiceStep(v) && v.Todo == actions.ActionStop {
			delete(watched, v.Target.Service())
		}
		if watch {
			baseline, err := e.restartBaseline(ctx, v.Target.Service(), restartsBefore)
			if err != nil {
				return steps, errors.Join(append(failures, err)...)
			}
			// reported as succeeded once it has settled
			watched[v.Target.Service()] = settleWatch{action: v, restarts: baseline}
		} else if e.Tracker != nil && isServiceStep(v) {
			e.Tracker.ServiceSucceeded(ctx, v)
		}

		if isServiceStep(v) {
			if v.Todo == actions.ActionEnable || v.Todo == actions.ActionDisable {
				steps++
				continue
			}
			if endState, ok := v.GetServiceUntilState(); ok {
				// we know exact what state it should be in, don't bother guessing
				expectedServices[v.Target.Service()] = services.ServiceState(endState)
				steps++
				continue
			}
			lastAction[v.Target.Service()] = v
		}
		steps++
	}

	interrupted := ctx.Err() != nil
	if err := e.checkServices(ctx, watched, lastServiceAction, lastAction, expectedServices); err != nil {
		failures = append(failures, err)
	}
	if stopFailed || interrupted {
		return steps, errors.Join(failures...)
	}
	// a removal isn't planned again, so it also happens if the checks were interrupted
	cleanupCtx := context.WithoutCancel(ctx)
	for _, v := range all[cut:] {
		if e.Verbose {
			log.Infof("%v. %v", steps+1, v.Pretty())
		}
		if e.OnStep != nil {
			e.OnStep(steps, plan.Size(), v)
		}
		if err := e.executeAction(cleanupCtx, v); err != nil {
			return steps, errors.Join(append(failures, err)...)
		}
		steps++
	}
	return steps, errors.Join(failures...)
}

// checkServices verifies that the services ended up as the actions intended
func (e *Executor) checkServices(ctx context.Context, watched map[string]settleWatch, lastServiceAction time.Time, lastAction map[string]actions.Action, expectedServices services.ServicesSlice) error {
	var failures []error
	if len(watched) > 0 {
		failed, err := e.unsettled(ctx, watched, lastServiceAction)
		if err != nil {
			return errors.Join(append(failures, err)...)
		}
		for _, name := range slices.Sorted(maps.Keys(watched)) {
			action := watched[name].action
			err, bad := failed[name]
			if !bad {
				if e.Tracker != nil {
					e.Tracker.ServiceSucceeded(ctx, action)
				}
				continue
			}
			if e.Tracker != nil {
				e.Tracker.ServiceFailed(ctx, action, err)
			}
			log.Warn("service did not stay up", "service", name, "action", action.Todo, "error", err)
			failures = append(failures, &ServiceActionError{Service: name, Component: action.Parent, Action: action.Todo, Err: err})
			delete(lastAction, name)
			delete(expectedServices, name)
		}
	}

	// verify services are in their expected end state (i.e. the result of the last service change command)
	serviceDiffs := make([]serviceComparison, 0, len(expectedServices))
	for k, v := range lastAction {
		serv, err := e.host.GetService(ctx, k)
		if err != nil {
			if errors.Is(err, services.ErrServiceNotFound) && (v.Todo == actions.ActionStop || v.Todo == actions.ActionDisable) {
				// nothing to do if the service is fully gone
				continue
			}
			return errors.Join(append(failures, fmt.Errorf("unable to get service %v for final check: %w", k, err))...)
		}

		finalState := services.StateUnknown
		timeout := v.EffectiveTimeout(e.defaultTimeout)
		switch v.Todo {
		case actions.ActionRestart, actions.ActionStart, actions.ActionReload:
			finalState = services.StateActive
		case actions.ActionStop:
			finalState = services.StateInactive
		case actions.ActionEnable, actions.ActionDisable:
		default:
			return errors.Join(append(failures, fmt.Errorf("unknown service action state: %v", v))...)
		}
		if finalState != services.StateUnknown && finalState != services.StateInternalWildcard {
			expectedServices[serv.Name] = finalState
			serviceDiffs = append(serviceDiffs, serviceComparison{
				service:  serv.Name,
				expected: finalState,
				timeout:  timeout,
			})
		}
	}
	finalState := struct {
		finalServices services.ServicesSlice
		failed        []string
		mu            sync.RWMutex
	}{
		finalServices: make(services.ServicesSlice),
	}
	var servWG sync.WaitGroup
	for _, v := range serviceDiffs {
		serv := v.service
		state := v.expected
		timeout := v.timeout
		servWG.Add(1)
		go func(serv string, state services.ServiceState, timeout int) {
			defer servWG.Done()
			err := e.host.WaitUntilState(ctx, serv, state, timeout)
			if err == nil {
				finalState.mu.Lock()
				finalState.finalServices[serv] = state
				finalState.mu.Unlock()
				return
			}
			if errors.Is(err, services.ErrStateChangeFailed) && state == services.StateActive && e.gracePeriod > 0 {
				if recErr := waitForRecovery(ctx, e.host, serv, e.gracePeriod, e.recoveryPollInterval); recErr == nil {
					finalState.mu.Lock()
					finalState.finalServices[serv] = state
					finalState.mu.Unlock()
					return
				}
			}
			if !errors.Is(err, services.ErrOperationTimedOut) {
				log.Warnf("Error waiting for final service %v check: %v", serv, err)
			}
			fserv, err := e.host.GetService(ctx, serv)
			if err != nil {
				if errors.Is(err, services.ErrServiceNotFound) && state == services.StateInactive {
					// nothing to do if the service is fully gone
					return
				}
				finalState.mu.Lock()
				finalState.failed = append(finalState.failed, serv)
				finalState.finalServices[serv] = services.StateUnknown
				finalState.mu.Unlock()
				return
			}
			finalState.mu.Lock()
			finalState.failed = append(finalState.failed, serv)
			finalState.finalServices[serv] = fserv.State
			finalState.mu.Unlock()
		}(serv, state, timeout)
	}
	servWG.Wait()
	if len(finalState.failed) > 0 {
		slices.Sort(finalState.failed)
		failures = append(failures, &FinalStateUnhealthyError{
			Expected: expectedServices,
			Actual:   finalState.finalServices,
			Failed:   finalState.failed,
		})
	}
	return errors.Join(failures...)
}

func (e *Executor) executeAction(ctx context.Context, v actions.Action) error {
	handlers, ok := handlerList[v.Target.Kind]
	if !ok {
		return fmt.Errorf("unsupported resource type: %v for target %v", v.Target.Kind, v.Target)
	}

	handler, ok := handlers[v.Todo]
	if !ok {
		return fmt.Errorf("no %v handler registered for action type %v", v.Target.Kind, v.Todo)
	}
	return handler(ctx, e, v)
}
