package plan

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"slices"
	"strings"

	"github.com/sergi/go-diff/diffmatchpatch"
	"primamateria.systems/materia/pkg/actions"
	"primamateria.systems/materia/pkg/components"
)

// Fingerprint identifies what the plan writes or removes for a component, empty if it changes nothing
func (p *Plan) Fingerprint(component string) string {
	dmp := diffmatchpatch.New()
	var changes []string
	for _, a := range p.getResourceChanges(component) {
		if a.Todo.IsServiceAction() {
			continue
		}
		content := dmp.DiffText2(a.DiffContent)
		// secrets carry no diff, so a new value would go unnoticed
		if a.Target.Kind == components.ResourceTypePodmanSecret {
			content = fmt.Sprintf("%x", sha256.Sum256([]byte(a.Target.Content)))
		}
		changes = append(changes, fmt.Sprintf("%v %q %q", a.Todo, a.Target.Path, content))
	}
	if len(changes) == 0 {
		return ""
	}
	// the order in which the planner adds actions is not stable
	slices.Sort(changes)
	sum := sha256.Sum256([]byte(strings.Join(changes, "\n")))
	return hex.EncodeToString(sum[:])
}

// DeferComponent leaves a component out of the plan altogether
func (p *Plan) DeferComponent(component string) {
	p.deferred = true
	raw, ok := p.changesMap.Get(component)
	if !ok {
		return
	}
	changes := raw.(*componentChanges)
	p.size -= len(changes.resourceChanges) + len(changes.serviceChanges)
	p.changesMap.Remove(component)
	p.dropUnneededReload()
}

// DeferService leaves out the actions that would bring the service up with what is already on disk
func (p *Plan) DeferService(component, service string) {
	p.deferred = true
	raw, ok := p.changesMap.Get(component)
	if !ok {
		return
	}
	changes := raw.(*componentChanges)
	kept := changes.serviceChanges[:0]
	for _, a := range changes.serviceChanges {
		if a.Target.Service() == service && (a.Todo == actions.ActionStart || a.Todo == actions.ActionRestart || a.Todo == actions.ActionReload) {
			p.size--
			continue
		}
		kept = append(kept, a)
	}
	changes.serviceChanges = kept
}

// dropUnneededReload removes the daemon-reload if nothing is left that changes a file
func (p *Plan) dropUnneededReload() {
	for _, component := range p.listComponents() {
		if p.Fingerprint(component) != "" {
			return
		}
	}
	p.needReload = false
	p.size -= p.reloads
	p.reloads = 0
}

// Deferred reports whether something was left out of the plan to be done later
func (p *Plan) Deferred() bool {
	return p.deferred
}
