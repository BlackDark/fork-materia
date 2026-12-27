package commands

import (
	"context"
	"errors"
	"fmt"
	"time"

	"charm.land/log/v2"
	"github.com/knadh/koanf/v2"
	"github.com/urfave/cli/v3"
	"primamateria.systems/materia/pkg/components"
	"primamateria.systems/materia/pkg/materia"
	"primamateria.systems/materia/pkg/notify"
	"primamateria.systems/materia/pkg/plan"
)

var ErrRolledBack = errors.New("update rolled back")

func executeAndSave(ctx context.Context, m *materia.Materia, p *plan.Plan) (materia.ExecutionReport, error) {
	rep, err := m.Execute(ctx, p)
	if serr := m.SaveExecution(ctx, p, rep); serr != nil {
		log.Warnf("unable to save execution report: %v", serr)
	}
	return rep, err
}

// RunExecute always returns the final plan executed (which may differ due to rollback), the final plans report, and any errors
// Shared between cli and server
func RunExecute(ctx context.Context, m *materia.Materia, aplan *plan.Plan) (finalPlan *plan.Plan, finalReport materia.ExecutionReport, err error) {
	start := time.Now()
	rolledBack := false
	finalPlan = aplan
	defer func() {
		m.SaveRun(materia.RunResult{
			Start:      start,
			End:        time.Now(),
			Success:    err == nil,
			RolledBack: rolledBack,
			Plan:       finalPlan.Steps(),
		})
		if merr := m.SaveMetrics(ctx); merr != nil {
			log.Warnf("unable to save metrics: %v", merr)
		}
	}()
	// saving this run can rotate the last successful one out, so look it up first
	var applied map[string]string
	if m.Rollback {
		var aerr error
		applied, aerr = m.LastAppliedRevisions(ctx)
		if aerr != nil {
			log.Warnf("unable to find the last applied revisions: %v", aerr)
		}
	}
	finalReport, err = executeAndSave(ctx, m, aplan)
	rErr, ok := errors.AsType[*materia.NeedRollbackTypeError](err)
	if !ok {
		if err == nil && !aplan.Deferred() {
			if herr := m.ReleaseHold(ctx); herr != nil {
				log.Warnf("unable to release the held revision: %v", herr)
			}
		}
		return finalPlan, finalReport, err
	}

	rolledBack = true
	if nerr := m.Notifier.Notify(ctx, notify.NotifyRollback, fmt.Sprintf("Rollback initiated; Reason: %v", rErr)); nerr != nil {
		log.Warnf("rolling back but failed to send rollback notification: %v", nerr)
	}
	failed := m.Revisions(ctx)
	if err := m.Source.Rollback(ctx, applied); err != nil {
		return finalPlan, finalReport, fmt.Errorf("rollback failed: %w", err)
	}
	// recorded first, so the revision stays held even if the rollback doesn't get through
	if err := m.HoldRevision(ctx, failed, m.Revisions(ctx), rErr); err != nil {
		log.Warnf("unable to hold back the failed revision, the next run applies it again: %v", err)
	}
	// the manifest, snippets and attributes in memory are still those of the failed revision
	if err := m.Sync(ctx, nil, true); err != nil {
		return finalPlan, finalReport, fmt.Errorf("unable to load the rolled back sources: %w", err)
	}
	// pass nil facts to force a fresh facts gathering
	rollbackPlan, err := RunPlan(ctx, m, nil)
	if err != nil {
		return finalPlan, finalReport, fmt.Errorf("rollback plan generation failed: %w", err)
	}
	finalPlan = rollbackPlan
	finalReport, err = executeAndSave(ctx, m, rollbackPlan)
	if err != nil {
		return finalPlan, finalReport, fmt.Errorf("rollback execution failed: %w", err)
	}
	return finalPlan, finalReport, nil
}

func UpdateCmd(ctx context.Context, k *koanf.Koanf, quiet bool) error {
	m, err := SetupFromCli(ctx, k)
	if err != nil {
		return err
	}
	defer func() {
		if err := m.Close(); err != nil {
			log.Warnf("error closing materia: %v", err)
		}
	}()
	if err := RunSync(ctx, m, nil); err != nil {
		return err
	}

	if !quiet {
		fmt.Println("Gathering facts")
	}
	facts, err := RunFacts(ctx, m)
	if err != nil {
		return err
	}
	if !quiet {
		fmt.Println("Generating plan")
	}
	aplan, err := RunPlan(ctx, m, facts)
	if err != nil {
		return err
	}
	if !quiet {
		fmt.Println(aplan.Pretty())
		fmt.Println("Executing plan")
	}
	return executeUpdate(ctx, m, aplan, quiet)
}

func executeUpdate(ctx context.Context, m *materia.Materia, aplan *plan.Plan, quiet bool) error {
	// From this point on we log or concatenate errors
	finalPlan, report, exErr := RunExecute(ctx, m, aplan)
	if exErr != nil {
		log.Warnf("Execution: %v/%v steps completed", report.StepsCompleted, report.TotalSteps)
	}
	// may want to compare plan values in the future and not just that its the same pointer
	rolledBack := finalPlan != aplan
	if !quiet && rolledBack {
		fmt.Printf("Rollback plan:\n%v", finalPlan.Pretty())
	}
	saveErr := m.SavePlan(ctx, finalPlan)
	if exErr == nil && rolledBack {
		exErr = fmt.Errorf("%w: %v/%v rollback steps completed", ErrRolledBack, report.StepsCompleted, report.TotalSteps)
	}
	return errors.Join(exErr, saveErr)
}

// RetryCmd lifts every wait, so the next update tries held and failed things again
func RetryCmd(ctx context.Context, k *koanf.Koanf) error {
	m, err := SetupFromCli(ctx, k)
	if err != nil {
		return err
	}
	defer func() {
		if err := m.Close(); err != nil {
			log.Warnf("error closing materia: %v", err)
		}
	}()
	return m.ForceRetry(ctx)
}

func RemoveCmd(ctx context.Context, k *koanf.Koanf, comp string) error {
	m, err := SetupFromCli(ctx, k)
	if err != nil {
		return err
	}
	defer func() {
		if err := m.Close(); err != nil {
			log.Warnf("error closing materia: %v", err)
		}
	}()

	err = m.CleanComponent(ctx, comp)
	if err != nil {
		if errors.Is(err, components.ErrCorruptComponent) {
			return cli.Exit("Component is corrupted, try `materia doctor` instead", 1)
		}
		return cli.Exit(fmt.Sprintf("error removing component: %v", err), 1)
	}
	fmt.Printf("component %v removed succesfully\n", comp)
	return nil
}

func CleanCmd(ctx context.Context, k *koanf.Koanf, force bool) error {
	m, err := SetupFromCli(ctx, k)
	if err != nil {
		return err
	}
	defer func() {
		if err := m.Close(); err != nil {
			log.Warnf("error closing materia: %v", err)
		}
	}()

	return m.Clean(ctx, force)
}
