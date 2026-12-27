package executor

import (
	"context"
	"errors"
	"fmt"
	"time"

	"charm.land/log/v2"
	"primamateria.systems/materia/pkg/actions"
	"primamateria.systems/materia/pkg/components"
	"primamateria.systems/materia/pkg/services"
)

type ServiceUnhealthyError struct {
	name string
	err  error
}

func (e *ServiceUnhealthyError) Error() string {
	return fmt.Sprintf("service %v unhealthy: %v", e.name, e.err)
}

type ServiceManager interface {
	ApplyService(context.Context, string, services.ServiceAction, int) error
	GetService(context.Context, string) (*services.Service, error)
	RunOneshotCommand(context.Context, int, string, []string) error
	WaitUntilState(context.Context, string, services.ServiceState, int) error
}

func getServiceType(a actions.Action) (services.ServiceAction, error) {
	switch a.Todo {
	case actions.ActionDisable:
		return services.ServiceDisable, nil
	case actions.ActionEnable:
		return services.ServiceEnable, nil
	case actions.ActionReload:
		if a.Target.Kind == components.ResourceTypeHost {
			return services.ServiceReloadUnits, nil
		}
		return services.ServiceReloadService, nil
	case actions.ActionRestart:
		return services.ServiceRestart, nil
	case actions.ActionStart:
		return services.ServiceStart, nil
	case actions.ActionStop:
		return services.ServiceStop, nil
	default:
		panic(fmt.Sprintf("unexpected actions.ActionType: %#v", a))
	}
}

func waitForRecovery(ctx context.Context, sm ServiceManager, name string, gracePeriod, pollInterval time.Duration) error {
	if gracePeriod <= 0 {
		return services.ErrStateChangeFailed
	}
	serv, err := sm.GetService(ctx, name)
	if err != nil {
		return err
	}
	if serv.State == services.StateActive {
		return nil
	}
	if !serv.HasAutoRestart() {
		return services.ErrStateChangeFailed
	}
	if pollInterval <= 0 {
		pollInterval = time.Second
	}
	log.Infof("service %v failed transiently with Restart=%v, waiting up to %v for recovery", name, serv.Restart, gracePeriod)
	ticker := time.NewTicker(pollInterval)
	defer ticker.Stop()
	timer := time.NewTimer(gracePeriod)
	defer timer.Stop()
	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-timer.C:
			return fmt.Errorf("%w: service %v did not recover within %v", services.ErrStateChangeFailed, name, gracePeriod)
		case <-ticker.C:
			serv, err := sm.GetService(ctx, name)
			if err != nil {
				return err
			}
			if serv.State == services.StateActive {
				log.Infof("service %v recovered to active state", name)
				return nil
			}
		}
	}
}

func (e *Executor) modifyService(ctx context.Context, command actions.Action) error {
	if err := command.Validate(); err != nil {
		return err
	}
	res := command.Target
	if !res.IsQuadlet() && (res.Kind != components.ResourceTypeUnit && res.Kind != components.ResourceTypeHost) {
		return fmt.Errorf("tried to modify resource %v as a service", res)
	}
	timeout := command.EffectiveTimeout(e.defaultTimeout)
	if err := res.Validate(); err != nil {
		return fmt.Errorf("invalid resource when modifying service: %w", err)
	}
	cmd, err := getServiceType(command)
	if err != nil {
		return err
	}
	log.Debugf("%v service %v", cmd, res.Service())

	err = e.host.ApplyService(ctx, res.Service(), cmd, timeout)
	if err != nil {
		if errors.Is(err, services.ErrStateChangeFailed) {
			if (cmd == services.ServiceStart || cmd == services.ServiceRestart) && e.gracePeriod > 0 {
				if recErr := waitForRecovery(ctx, e.host, res.Service(), e.gracePeriod, e.recoveryPollInterval); recErr == nil {
					e.markRecovered(res.Service())
					return nil
				}
			}
			return &ServiceUnhealthyError{res.Service(), err}
		}
		return err
	}
	return nil
}

func (e *Executor) markRecovered(service string) {
	if e.recovered != nil {
		e.recovered[service] = true
	}
}

func (e *Executor) waitService(ctx context.Context, command actions.Action) error {
	if err := command.Validate(); err != nil {
		return err
	}
	endState, ok := command.GetServiceUntilState()
	if !ok {
		return nil
	}
	res := command.Target
	if !res.IsQuadlet() && (res.Kind != components.ResourceTypeUnit && res.Kind != components.ResourceTypeHost) {
		return fmt.Errorf("tried to wait on resource %v as a service", res)
	}

	timeout := command.EffectiveTimeout(e.defaultTimeout)

	if err := res.Validate(); err != nil {
		return fmt.Errorf("invalid resource when modifying service: %w", err)
	}
	log.Debugf("service %v waiting for %v", res.Service(), endState)

	desiredState := services.NewServiceState(endState)
	err := e.host.WaitUntilState(ctx, res.Service(), desiredState, timeout)
	if err != nil {
		if errors.Is(err, services.ErrStateChangeFailed) {
			if desiredState == services.StateActive && e.gracePeriod > 0 {
				if recErr := waitForRecovery(ctx, e.host, res.Service(), e.gracePeriod, e.recoveryPollInterval); recErr == nil {
					e.markRecovered(res.Service())
					return nil
				}
			}
			return &ServiceUnhealthyError{res.Service(), err}
		}
		return err
	}
	return nil
}
