package rpc

import (
	"context"
	"encoding/json"
	"fmt"

	"github.com/varlink/go/varlink"
	"primamateria.systems/materia/pkg/actions"
	varlinkapi "primamateria.systems/materia/pkg/api"
)

type AgentConfig struct {
	Socket string
}

func (c *AgentConfig) Validate() error {
	return nil
}

type Agent struct {
	socket string
}

func NewAgent(cfg AgentConfig) (*Agent, error) {
	if err := cfg.Validate(); err != nil {
		return nil, err
	}
	s := cfg.Socket
	var err error
	if s == "" {
		s, err = SocketPath()
		if err != nil {
			return nil, err
		}
	}
	return &Agent{
		socket: s,
	}, nil
}

func (a *Agent) Facts(ctx context.Context, path *string) error {
	conn, err := varlink.NewConnection(ctx, a.socket)
	if err != nil {
		return err
	}
	defer func() { _ = conn.Close() }()

	factsJson, err := varlinkapi.Facts().Call(ctx, conn, path)
	if err != nil {
		return err
	}
	facts, err := json.MarshalIndent(factsJson, "", "  ")
	if err != nil {
		return err
	}
	fmt.Println(string(facts))
	return nil
}

func (a *Agent) Plan(ctx context.Context) error {
	conn, err := varlink.NewConnection(ctx, a.socket)
	if err != nil {
		return err
	}
	defer func() { _ = conn.Close() }()

	plan_out, len_out, err := varlinkapi.Plan().Call(ctx, conn)
	if err != nil {
		return err
	}
	if len_out > 0 {
		var actions []actions.Action
		err = json.Unmarshal([]byte(plan_out), &actions)
		if err != nil {
			return err
		}
		fmt.Println("Generated Plan:")
		for _, a := range actions {
			fmt.Println(a.Pretty())
		}
	} else {
		fmt.Println("No changes made")
	}

	return nil
}

func (a *Agent) Sync(ctx context.Context, revision *string) error {
	conn, err := varlink.NewConnection(ctx, a.socket)
	if err != nil {
		return err
	}
	defer func() { _ = conn.Close() }()
	err = varlinkapi.Sync().Call(ctx, conn, revision)
	if err != nil {
		return err
	}
	return nil
}

func (a *Agent) Update(ctx context.Context) error {
	conn, err := varlink.NewConnection(ctx, a.socket)
	if err != nil {
		return err
	}
	defer func() { _ = conn.Close() }()
	receive, err := varlinkapi.Update().Send(ctx, conn, varlink.More)
	if err != nil {
		return err
	}
	var reported int64
	for {
		steps, flags, err := receive(ctx)
		if err != nil {
			return err
		}
		if flags&varlink.Continues == 0 {
			fmt.Printf("Update ran: %v actions taken\n", steps)
			return nil
		}
		if steps != reported {
			fmt.Printf("%v actions completed\n", steps)
			reported = steps
		}
	}
}
