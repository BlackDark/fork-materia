package materia

import (
	"context"
	"errors"
	"fmt"
	"time"

	"charm.land/log/v2"
	"primamateria.systems/materia/pkg/plan"
)

var ErrNeedRollback = errors.New("need rollback")

type NeedRollbackTypeError struct {
	Reason error
}

func (e *NeedRollbackTypeError) Error() string {
	return fmt.Sprintf("need rollback: %v", e.Reason)
}

type ExecutionReport struct {
	Timestamp      time.Time
	StepsCompleted int
	TotalSteps     int
	// Applied reports whether the source revision is safe to roll back to, nil to go by Error
	Applied *bool
	Error   error
}

// Execute always returns StepsCompleted in its ExecutionReport, even if it errors out
func (m *Materia) Execute(ctx context.Context, aplan *plan.Plan) (ExecutionReport, error) {
	if err := m.lock(ctx); err != nil {
		return ExecutionReport{}, err
	}
	defer m.unlock()

	defer func() {
		if m.Executor.CleanupComponents {
			m.validatePostExecute(ctx)
		}
	}()

	startTime := time.Now()
	pending, err := m.recordPendingServices(ctx, aplan)
	if err != nil {
		return ExecutionReport{Timestamp: startTime, TotalSteps: aplan.Size(), Error: err}, err
	}
	failedBefore := pending.failed()
	m.Executor.Tracker = pending
	defer func() { m.Executor.Tracker = nil }()

	steps, err := m.Executor.Execute(ctx, aplan)
	result := judge(aplan, err, failedBefore, len(pending.entries) > 0)
	// an interrupted run has not verified anything
	applied := result.applied && ctx.Err() == nil
	report := ExecutionReport{
		Timestamp:      startTime,
		StepsCompleted: steps,
		TotalSteps:     aplan.Size(),
		Applied:        &applied,
	}

	if m.Rollback && result.rollback != nil {
		rollbackErr := &NeedRollbackTypeError{result.rollback}
		applied = false
		report.Error = rollbackErr
		return report, rollbackErr
	}
	report.Error = err
	return report, err
}

func (m *Materia) validatePostExecute(ctx context.Context) {
	problems, err := m.ValidateComponents(ctx)
	if err != nil {
		log.Warnf("error cleaning up execution: %v", err)
	}
	for _, v := range problems {
		log.Infof("component %v failed to install, purging", v)
		err := m.Host.PurgeComponentByName(v)
		if err != nil {
			log.Warnf("error purging component: %v", err)
		}
	}
}
