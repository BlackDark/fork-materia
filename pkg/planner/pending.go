package planner

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"charm.land/log/v2"
	"go.podman.io/podman/v6/pkg/systemd/parser"
	"primamateria.systems/materia/pkg/actions"
	"primamateria.systems/materia/pkg/components"
	"primamateria.systems/materia/pkg/containers"
	"primamateria.systems/materia/pkg/manifests"
	"primamateria.systems/materia/pkg/plan"
	"primamateria.systems/materia/pkg/services"
)

var retryableActions = []actions.ActionType{
	actions.ActionStart,
	actions.ActionStop,
	actions.ActionRestart,
	actions.ActionReload,
}

// PendingFromAction returns the record to keep until the action succeeds, if it is one that gets retried
func PendingFromAction(a actions.Action) (plan.PendingService, bool) {
	if !slices.Contains(retryableActions, a.Todo) || a.Target.Kind == components.ResourceTypeHost {
		return plan.PendingService{}, false
	}
	timeout, _ := a.GetServiceTimeout()
	minTimeout, _ := a.GetServiceMinTimeout()
	until, _ := a.GetServiceUntilState()
	return plan.PendingService{
		Service:    a.Target.Service(),
		Action:     a.Todo.String(),
		Component:  a.Parent,
		Resource:   a.Target.Path,
		HostObject: a.Target.HostObject,
		Timeout:    timeout,
		MinTimeout: minTimeout,
		UntilState: until,
	}, true
}

type pendingVerdict int

const (
	pendingSettled pendingVerdict = iota // not needed anymore
	pendingRun
	pendingHold // keep it, but don't touch the unit now
)

// AddPendingServices merges the service actions left over from earlier runs into the plan.
// Those that are not needed anymore are marked as settled.
func (p *Planner) AddPendingServices(ctx context.Context, actionPlan *plan.Plan, assigned []*components.Component, pending []plan.PendingService) error {
	// computed first, deferring takes changes out of the plan
	changed := changedComponents(actionPlan)
	waiting := deferBackedOff(actionPlan, pending, time.Now())
	planned := make(map[string][]actions.ActionType)
	for _, step := range actionPlan.Steps() {
		if record, ok := PendingFromAction(step); ok {
			planned[record.Service] = append(planned[record.Service], step.Todo)
		}
	}
	comps := componentsByName(assigned)
	needReload := false
	for _, entry := range pending {
		if waiting[entry.Service] {
			continue
		}
		if entry.HeldBack {
			// the plan brings the files and their service actions, unless the change was reverted
			if !changed[entry.Component] {
				actionPlan.Settle(entry.Service)
			}
			continue
		}
		act, verdict, err := p.pendingAction(ctx, comps[entry.Component], entry)
		if err != nil {
			return fmt.Errorf("unable to check pending %v of %v: %w", entry.Action, entry.Service, err)
		}
		if verdict == pendingSettled {
			actionPlan.Settle(entry.Service)
		}
		if verdict != pendingRun {
			continue
		}
		// whatever the plan does anyway wins, except that a reload doesn't replace a restart
		covered := slices.ContainsFunc(planned[entry.Service], func(t actions.ActionType) bool {
			return t != actions.ActionReload || act.Todo == actions.ActionReload
		})
		if covered {
			needReload = needReload || act.Todo != actions.ActionStop
			continue
		}
		log.Info("retrying unfinished service action", "service", entry.Service, "action", entry.Action)
		if err := actionPlan.Add(act); err != nil {
			// a bad entry must not block every later plan
			log.Warn("dropping invalid pending service action", "service", entry.Service, "action", entry.Action, "error", err)
			actionPlan.Settle(entry.Service)
			continue
		}
		needReload = needReload || act.Todo != actions.ActionStop
	}
	// the run that wrote the files may have ended before systemd loaded them
	reloads := slices.ContainsFunc(actionPlan.Steps(), func(a actions.Action) bool {
		return a.Todo == actions.ActionReload && a.Target.Kind == components.ResourceTypeHost
	})
	if !needReload || reloads {
		return nil
	}
	return actionPlan.Add(actions.Action{
		Todo:   actions.ActionReload,
		Parent: components.RootComponent,
		Target: components.Resource{Kind: components.ResourceTypeHost},
	})
}

// deferBackedOff takes out of the plan what failed too recently to be tried again, and returns those services.
// A change to the component ends the wait.
func deferBackedOff(actionPlan *plan.Plan, pending []plan.PendingService, now time.Time) map[string]bool {
	waiting := make(map[string]bool)
	blocked := make(map[string]bool)
	for _, entry := range pending {
		content := actionPlan.Fingerprint(entry.Component)
		reverted := entry.HeldBack && content == ""
		// files that are about to be written need their services to follow, unless those files are being held back
		written := content != "" && (content != entry.Content || !entry.BlocksComponent)
		if reverted || written || !entry.NextAttempt.After(now) {
			continue
		}
		waiting[entry.Service] = true
		blocked[entry.Component] = blocked[entry.Component] || entry.BlocksComponent && content != ""
		log.Warn("waiting before retrying service action", "service", entry.Service, "action", entry.Action,
			"attempts", entry.Attempts, "first_failure", entry.FirstFailure.Format(time.RFC3339), "next_attempt", entry.NextAttempt.Format(time.RFC3339))
	}
	for _, entry := range pending {
		switch {
		case blocked[entry.Component]:
			waiting[entry.Service] = true
			actionPlan.DeferComponent(entry.Component)
		case waiting[entry.Service]:
			actionPlan.DeferService(entry.Component, entry.Service)
		}
	}
	return waiting
}

// changedComponents returns the components the plan writes or removes something for
func changedComponents(p *plan.Plan) map[string]bool {
	result := make(map[string]bool)
	for _, step := range p.Steps() {
		if !step.Todo.IsServiceAction() {
			result[step.Parent] = true
		}
	}
	return result
}

func componentsByName(comps []*components.Component) map[string]*components.Component {
	result := make(map[string]*components.Component, len(comps))
	for _, c := range comps {
		result[c.InstanceName()] = c
	}
	return result
}

func findServiceResource(comp *components.Component, service string) (components.Resource, bool) {
	for _, r := range comp.Resources.List() {
		if (r.IsQuadlet() || r.Kind == components.ResourceTypeUnit) && comp.InstantiateResource(r).Service() == service {
			return r, true
		}
	}
	return components.Resource{}, false
}

func findServiceManifest(comp *components.Component, service string) (manifests.ServiceManifest, bool) {
	for _, sm := range comp.ServiceManifests.List() {
		if services.PathToService(sm.Service) == service {
			return sm, true
		}
	}
	return manifests.ServiceManifest{}, false
}

// pendingAction rebuilds the action of a pending entry and decides whether it still has to run.
// comp is nil if the component is no longer assigned to this host.
func (p *Planner) pendingAction(ctx context.Context, comp *components.Component, entry plan.PendingService) (actions.Action, pendingVerdict, error) {
	var none actions.Action
	index := slices.IndexFunc(retryableActions, func(t actions.ActionType) bool { return t.String() == entry.Action })
	if index < 0 || entry.Service == "" || entry.Component == "" {
		return none, pendingSettled, nil
	}
	todo := retryableActions[index]

	var res components.Resource
	var sm manifests.ServiceManifest
	var hasResource, hasManifest bool
	if comp != nil {
		res, hasResource = findServiceResource(comp, entry.Service)
		sm, hasManifest = findServiceManifest(comp, entry.Service)
	}
	if hasManifest && sm.State == manifests.ServiceStateInert {
		return none, pendingSettled, nil
	}
	if todo != actions.ActionStop && !hasResource && !hasManifest {
		return none, pendingSettled, nil
	}

	live, err := p.Host.GetService(ctx, entry.Service)
	if errors.Is(err, services.ErrServiceNotFound) {
		live = &services.Service{Name: entry.Service, State: services.StateInactive}
	} else if err != nil {
		return none, pendingSettled, err
	}
	running := live.State == services.StateActive || live.State == services.StateActivating || live.State == services.StateReloading

	if todo == actions.ActionStop {
		if (hasManifest && sm.CanStart()) || !running {
			return none, pendingSettled, nil
		}
		act := actions.Action{
			Todo:   todo,
			Parent: entry.Component,
			Target: components.Resource{
				Parent:     entry.Component,
				Path:       entry.Resource,
				HostObject: entry.HostObject,
				Kind:       components.FindResourceType(entry.Resource),
			},
		}
		if entry.Timeout != 0 {
			act = act.With(actions.WithServiceTimeout(entry.Timeout))
		}
		if entry.MinTimeout != 0 {
			act = act.With(actions.WithServiceMinTimeout(entry.MinTimeout))
		}
		if entry.UntilState != "" {
			act = act.With(actions.WithServiceUntilState(entry.UntilState))
		}
		return act, pendingRun, nil
	}

	if (hasManifest && sm.IsOneshot()) || live.Type == "oneshot" {
		// restarting would kill a job that is still running
		if live.State == services.StateActivating || live.State == services.StateDeactivating {
			return none, pendingHold, nil
		}
		// a finished job leaves no usable timestamp, so only a failed unit shows it has to run again
		if !entry.AttemptedAt.IsZero() && live.State != services.StateFailed {
			return none, pendingSettled, nil
		}
	}
	// systemd may have finished the job without anyone seeing whether the service stayed up
	unverified := entry.Unverified && !entry.AttemptedAt.IsZero()
	if unverified {
		switch {
		case live.NRestarts > 0:
			// it crashed since, and may only look active right now
			todo = actions.ActionRestart
		case live.State == services.StateActive && (todo == actions.ActionStart || live.ActiveSince.After(entry.AttemptedAt)):
			// starting a running unit does nothing but has it watched again
			todo = actions.ActionStart
		}
	}
	switch todo {
	case actions.ActionStart:
		if !unverified && live.State == services.StateActive || (hasManifest && !sm.CanStart() && live.State != services.StateActive) {
			return none, pendingSettled, nil
		}
	case actions.ActionRestart:
		// it became active after we asked for the restart, so systemd finished the job on its own
		if !unverified && live.State == services.StateActive && !entry.AttemptedAt.IsZero() && live.ActiveSince.After(entry.AttemptedAt) {
			return none, pendingSettled, nil
		}
	case actions.ActionReload:
		// only a running service can be reloaded, anything else reads the new files when it starts
		if !running {
			return none, pendingSettled, nil
		}
	}

	if !hasResource {
		act, err := getServiceManifestAction(sm, comp, todo)
		return act, pendingRun, err
	}
	act, err := resourceActionWithMetadata(res, comp, todo)
	if err != nil {
		return none, pendingSettled, err
	}
	if hasManifest {
		act = applyServiceManifestAction(act, sm)
	}
	return act, pendingRun, nil
}

// AddImagePulls records which images the services the plan (re)starts need
func AddImagePulls(actionPlan *plan.Plan, assigned []*components.Component) {
	comps := componentsByName(assigned)
	built := builtImages(assigned)
	for _, step := range actionPlan.Steps() {
		if step.Todo != actions.ActionStart && step.Todo != actions.ActionRestart {
			continue
		}
		comp, ok := comps[step.Parent]
		if !ok || step.Target.Kind == components.ResourceTypeHost {
			continue
		}
		service := step.Target.Service()
		res, ok := findServiceResource(comp, service)
		if !ok {
			continue
		}
		containerResources, err := containersOf(comp, res)
		if err != nil {
			log.Warn("not pulling ahead for service", "service", service, "error", err)
			continue
		}
		for _, c := range containerResources {
			pull, ok, err := containerImagePull(comp, c)
			if err != nil {
				log.Warn("not pulling ahead for service", "service", service, "error", err)
				continue
			}
			if ok && !built[pull.Image] {
				actionPlan.AddImagePull(service, pull)
			}
		}
	}
}

// containersOf returns the containers that get recreated when the resource is restarted
func containersOf(comp *components.Component, res components.Resource) ([]components.Resource, error) {
	switch res.Kind {
	case components.ResourceTypeContainer:
		return []components.Resource{res}, nil
	case components.ResourceTypePod:
		var result []components.Resource
		for _, r := range comp.Resources.List() {
			if r.Kind != components.ResourceTypeContainer {
				continue
			}
			pod, err := quadletValue(comp, r, "Container", "Pod")
			if err != nil {
				return nil, err
			}
			if pod == res.Path {
				result = append(result, r)
			}
		}
		return result, nil
	default:
		return nil, nil
	}
}

// quadletValue reads a key the way quadlet does: drop-ins override the unit, the last one wins
func quadletValue(comp *components.Component, res components.Resource, group, key string) (string, error) {
	files := []components.Resource{res}
	var dropins []components.Resource
	for _, r := range comp.Resources.List() {
		if r.Kind == components.ResourceTypeDropin && strings.HasPrefix(r.Path, res.Path+".d/") {
			dropins = append(dropins, r)
		}
	}
	slices.SortFunc(dropins, func(a, b components.Resource) int { return strings.Compare(a.Path, b.Path) })
	value := ""
	for _, f := range append(files, dropins...) {
		unitfile := parser.NewUnitFile()
		if err := unitfile.Parse(f.Content); err != nil {
			return "", fmt.Errorf("error parsing %v: %w", f.Path, err)
		}
		if found, ok := unitfile.Lookup(group, key); ok {
			value = found
		}
	}
	return value, nil
}

func builtImages(comps []*components.Component) map[string]bool {
	result := make(map[string]bool)
	for _, comp := range comps {
		for _, r := range comp.Resources.List() {
			if r.Kind != components.ResourceTypeBuild {
				continue
			}
			tag, err := quadletValue(comp, r, "Build", "ImageTag")
			if err != nil {
				log.Warn("unable to read build unit", "resource", r.Path, "error", err)
				continue
			}
			result[tag] = true
		}
	}
	return result
}

var localTransports = []string{"containers-storage:", "dir:", "docker-archive:", "docker-daemon:", "oci:", "oci-archive:", "sif:"}

// containerImagePull reports false for images that can't or must not be pulled ahead of time
func containerImagePull(comp *components.Component, res components.Resource) (containers.ImagePull, bool, error) {
	var none containers.ImagePull
	values := make(map[string]string)
	read := func(r components.Resource, group string, keys ...string) error {
		for _, key := range keys {
			value, err := quadletValue(comp, r, group, key)
			if err != nil {
				return err
			}
			values[key] = value
		}
		return nil
	}
	if err := read(res, "Container", "Image", "Pull"); err != nil {
		return none, false, err
	}
	if strings.HasSuffix(values["Image"], ".image") {
		unit, err := comp.Resources.Get(values["Image"])
		if err != nil {
			return none, false, nil //nolint:nilerr // another component's unit, leave it to systemd
		}
		if err := read(unit, "Image", "Image", "AuthFile", "TLSVerify", "Creds"); err != nil {
			return none, false, err
		}
		if policy, err := quadletValue(comp, unit, "Image", "Policy"); err != nil {
			return none, false, err
		} else if policy != "" {
			values["Pull"] = policy
		}
	}
	image := strings.TrimPrefix(values["Image"], "docker://")
	policy := strings.ToLower(values["Pull"])
	if policy == "" {
		policy = "missing"
	}
	local := strings.HasSuffix(image, ".build") || strings.HasPrefix(image, "localhost/") ||
		slices.ContainsFunc(localTransports, func(t string) bool { return strings.HasPrefix(image, t) })
	// specifiers and variables are only resolved by systemd
	if image == "" || local || policy == "never" || values["Creds"] != "" || strings.ContainsAny(image+values["AuthFile"], "%$") {
		return none, false, nil
	}
	return containers.ImagePull{
		Image:         image,
		Policy:        policy,
		AuthFile:      values["AuthFile"],
		SkipTLSVerify: strings.EqualFold(values["TLSVerify"], "false"),
	}, true, nil
}
