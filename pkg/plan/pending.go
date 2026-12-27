package plan

import (
	"time"

	"primamateria.systems/materia/pkg/containers"
)

// PendingService is a service action that was planned but has not succeeded yet
type PendingService struct {
	Service    string `toml:"service"`
	Action     string `toml:"action"`
	Component  string `toml:"component"`
	Resource   string `toml:"resource"`
	HostObject string `toml:"host_object,omitempty"`
	Timeout    int    `toml:"timeout,omitempty"`
	MinTimeout int    `toml:"min_timeout,omitempty"`
	UntilState string `toml:"until_state,omitempty"`
	// AttemptedAt is when the action was last handed to systemd, zero if it never was
	AttemptedAt time.Time `toml:"attempted_at"`
	// HeldBack is set when the action only exists because of files that were not written
	HeldBack     bool      `toml:"held_back,omitempty"`
	Attempts     int       `toml:"attempts,omitempty"`
	FirstFailure time.Time `toml:"first_failure"`
	NextAttempt  time.Time `toml:"next_attempt"`
	// Content is the Plan.Fingerprint of the component when the action was planned
	Content string `toml:"content,omitempty"`
	// BlocksComponent is set when the files of the component wait for this service's image
	BlocksComponent bool `toml:"blocks_component,omitempty"`
	// Unapplied is set while the files written for the action are not part of an applied revision
	Unapplied bool `toml:"unapplied,omitempty"`
	// Unverified is set from the moment a start is attempted until the service has stayed up
	Unverified bool `toml:"unverified,omitempty"`
}

// Settle marks a pending action of the service as no longer needed
func (p *Plan) Settle(service string) {
	p.settled = append(p.settled, service)
}

func (p *Plan) Settled() []string {
	return p.settled
}

// AddImagePull records an image that has to be present before the service is (re)started
func (p *Plan) AddImagePull(service string, pull containers.ImagePull) {
	if p.pulls == nil {
		p.pulls = make(map[string][]containers.ImagePull)
	}
	p.pulls[service] = append(p.pulls[service], pull)
}

func (p *Plan) ImagePulls(service string) []containers.ImagePull {
	return p.pulls[service]
}
