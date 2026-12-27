package materia

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"time"

	"charm.land/log/v2"
	"github.com/BurntSushi/toml"
	"github.com/prometheus/common/expfmt"
	"github.com/sergi/go-diff/diffmatchpatch"
	"primamateria.systems/materia/pkg/actions"
	"primamateria.systems/materia/pkg/components"
	"primamateria.systems/materia/pkg/plan"
)

type planOutput struct {
	Timestamp        time.Time `toml:"timestamp" json:"timestamp"`
	Plan             []string  `toml:"plan" json:"plan"`
	ChangedResources []change  `json:"changed_resources" toml:"changed_resources"`
}

type executionOutput struct {
	Timestamp time.Time `json:"timestamp" toml:"timestamp"`

	Plan *plan.Plan `json:"plan" toml:"plan"`

	StartRevision string `json:"start_revision" toml:"start_revision"`
	EndRevision   string `json:"end_revision" toml:"end_revision"`

	TotalSteps     int `json:"total_steps" toml:"total_steps"`
	CompletedSteps int `json:"completed_steps" toml:"completed_steps"`

	// Successful is nil in files written before it was recorded
	Successful *bool `json:"successful" toml:"successful"`
	// SourceRevisions holds the revision of every source, keyed like SourceManager.Report
	SourceRevisions map[string]string `json:"source_revisions" toml:"source_revisions"`
}

func (o executionOutput) succeeded() bool {
	if o.Successful != nil {
		return *o.Successful
	}
	return (o.CompletedSteps == -1) || (o.CompletedSteps >= o.TotalSteps)
}

type change struct {
	ResourceName string `json:"resource_name" toml:"resource_name"`
	Before       string `json:"before" toml:"before"`
	After        string `json:"after" toml:"after"`
}

func (m *Materia) SaveExecution(ctx context.Context, p *plan.Plan, report ExecutionReport) error {
	sourceReps := m.Source.Report(ctx)
	reports := make([]SourceSyncReport, 0, len(sourceReps))
	revisions := make(map[string]string, len(sourceReps))
	for k, v := range sourceReps {
		revisions[k] = v.NewRevision
		newRep := SourceSyncReport{
			Name:          k,
			StartRevision: v.OldRevision,
			EndRevision:   v.NewRevision,
		}
		reports = append(reports, newRep)
	}
	applied := report.Error == nil && !p.Deferred()
	if report.Applied != nil {
		applied = *report.Applied
	}
	successful := applied && report.Error == nil && !p.Deferred()
	execOutput := executionOutput{
		Timestamp: report.Timestamp,

		Plan: p,

		TotalSteps:     report.TotalSteps,
		CompletedSteps: report.StepsCompleted,

		Successful:      &successful,
		SourceRevisions: revisions,
	}

	found := false
	for _, v := range reports {
		if v.Name == "materia" {
			execOutput.StartRevision = v.StartRevision
			execOutput.EndRevision = v.EndRevision
			found = true
			break
		}
	}
	if !found {
		return errors.New("invalid execution source report, no materia source")
	}
	content := bytes.NewBuffer([]byte{})
	err := toml.NewEncoder(content).Encode(execOutput)
	if err != nil {
		return fmt.Errorf("failed to encode output to TOML: %w", err)
	}
	err = m.saveOutput(ctx, "lastrun", content.Bytes())
	if applied {
		err = errors.Join(err, m.saveApplied(ctx, appliedDocument{report.Timestamp, revisions}))
	}
	return err
}

// LastAppliedRevisions returns the source revisions that were last applied successfully.
// It is empty if none are known to have been.
func (m *Materia) LastAppliedRevisions(ctx context.Context) (map[string]string, error) {
	// kept apart from the run files, as enough failed runs rotate the last successful one away
	applied, err := m.loadApplied(ctx)
	if err != nil {
		return nil, err
	}
	run, err := m.lastSuccessfulRun(ctx)
	if err != nil {
		return nil, err
	}
	// an older version only writes run files, so after a downgrade those are the newer record
	if run.Timestamp.After(applied.AppliedAt) || len(applied.SourceRevisions) == 0 {
		return run.SourceRevisions, nil
	}
	return applied.SourceRevisions, nil
}

// lastSuccessfulRun is empty if no saved execution is known to have succeeded
func (m *Materia) lastSuccessfulRun(ctx context.Context) (savedRun, error) {
	for i := 0; ; i++ {
		path := outputPath("lastrun", i)
		exists, err := m.Output.Exists(ctx, path)
		if err != nil || !exists {
			return savedRun{}, err
		}
		data, err := m.Output.Get(ctx, path)
		if err != nil {
			return savedRun{}, err
		}
		var run savedRun
		if _, err := toml.Decode(string(data), &run); err != nil {
			log.Warnf("skipping unreadable run file %v: %v", path, err)
			continue
		}
		if run.Successful && len(run.SourceRevisions) > 0 {
			return run, nil
		}
	}
}

// savedRun is only what's needed of a run file, so the format of the plan doesn't matter
type savedRun struct {
	Timestamp       time.Time         `toml:"timestamp"`
	Successful      bool              `toml:"successful"`
	SourceRevisions map[string]string `toml:"source_revisions"`
}

const appliedFile = "last-applied.toml"

type appliedDocument struct {
	AppliedAt       time.Time         `toml:"applied_at"`
	SourceRevisions map[string]string `toml:"source_revisions"`
}

func (m *Materia) loadApplied(ctx context.Context) (appliedDocument, error) {
	var none appliedDocument
	exists, err := m.Output.Exists(ctx, appliedFile)
	if err != nil || !exists {
		return none, err
	}
	data, err := m.Output.Get(ctx, appliedFile)
	if err != nil {
		return none, err
	}
	var applied appliedDocument
	if _, err := toml.Decode(string(data), &applied); err != nil {
		log.Warnf("ignoring unreadable file %v: %v", appliedFile, err)
		return none, nil
	}
	return applied, nil
}

func (m *Materia) saveApplied(ctx context.Context, applied appliedDocument) error {
	content := bytes.NewBuffer([]byte{})
	if err := toml.NewEncoder(content).Encode(applied); err != nil {
		return err
	}
	return m.Output.Install(ctx, appliedFile, content.Bytes())
}

func (m *Materia) SavePlan(ctx context.Context, p *plan.Plan) error {
	if p == nil {
		return errors.New("can't save a nonexistent plan")
	}
	planOutput := planOutput{
		Timestamp: time.Now(),
		Plan:      p.PrettyLines(),
	}
	dmp := diffmatchpatch.New()
	for _, a := range p.Steps() {
		if a.Todo == actions.ActionUpdate {
			before := dmp.DiffText1(a.DiffContent)
			after := dmp.DiffText2(a.DiffContent)
			if a.Target.Kind == components.ResourceTypePodmanSecret {
				before = "[redacted]"
				after = "[redacted]"
			}
			planOutput.ChangedResources = append(planOutput.ChangedResources, change{
				ResourceName: a.Target.Path,
				Before:       before,
				After:        after,
			})
		}
	}

	content := bytes.NewBuffer([]byte{})
	err := toml.NewEncoder(content).Encode(planOutput)
	if err != nil {
		return fmt.Errorf("failed to encode output to TOML: %w", err)
	}
	return m.saveOutput(ctx, "lastplan", content.Bytes())
}

func (m *Materia) saveOutput(ctx context.Context, name string, content []byte) error {
	if err := m.rotateOutput(ctx, name, 0); err != nil {
		return err
	}
	return m.Output.Install(ctx, outputPath(name, 0), content)
}

func outputPath(name string, index int) string {
	if index == 0 {
		return name + ".toml"
	}
	return fmt.Sprintf("%s-%d.toml", name, index)
}

// rotateOutput frees up filename-index by renaming the existing file to filename-index+1
func (m *Materia) rotateOutput(ctx context.Context, name string, index int) error {
	path := outputPath(name, index)
	exists, err := m.Output.Exists(ctx, path)
	if err != nil {
		return err
	}
	if !exists {
		return nil
	}
	if index+1 >= m.OutputMax {
		return m.Output.Remove(ctx, path)
	}
	// make room in the next slot first, then move this file into it
	if err := m.rotateOutput(ctx, name, index+1); err != nil {
		return err
	}
	return m.Output.Rename(ctx, path, outputPath(name, index+1))
}

func (m *Materia) SaveMetrics(ctx context.Context) error {
	// materia has it's own file writing primitives since we may not always have a filesystem
	// so manually do the same bits WriteToTextFile does
	gat, err := m.metricsReg.Gather()
	if err != nil {
		return err
	}
	buffer := bytes.NewBuffer([]byte{})
	for _, metriFam := range gat {
		_, err := expfmt.MetricFamilyToText(buffer, metriFam)
		if err != nil {
			return err
		}
	}
	return m.Output.Install(ctx, "metrics.prom", buffer.Bytes())
}
