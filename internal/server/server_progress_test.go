package server

import (
	"context"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"github.com/varlink/go/varlink"
	varlinkapi "primamateria.systems/materia/pkg/api"
)

// slowUpdate reports its progress like a real update, without needing a host
type slowUpdate struct {
	varlinkapi.VarlinkInterface
	fail bool
}

func (s *slowUpdate) Update(ctx context.Context, c varlinkapi.VarlinkCall) error {
	if !c.WantsMore() {
		return c.ReplyUpdate(ctx, 2)
	}
	progress := streamProgress(ctx, c)
	progress(0)
	progress(1)
	if s.fail {
		return c.ReplyUpdateFailed(ctx, "broken", 1, 2)
	}
	return c.ReplyUpdate(ctx, 2)
}

func dialSlowUpdate(t *testing.T, iface *slowUpdate) *varlink.Connection {
	t.Helper()
	serv, err := varlink.NewService("primamateria", "materia", "test", "https://primamateria.systems")
	require.NoError(t, err)
	require.NoError(t, serv.RegisterInterface(varlinkapi.VarlinkNew(iface)))
	addr := "unix:" + filepath.Join(t.TempDir(), "materia.sock")
	require.NoError(t, serv.Bind(t.Context(), addr))
	done := make(chan struct{})
	go func() {
		defer close(done)
		// stops by itself once the client is gone; Shutdown has a data race in the varlink library
		_ = serv.DoListen(context.Background(), 500*time.Millisecond)
	}()
	conn, err := varlink.NewConnection(t.Context(), addr)
	require.NoError(t, err)
	t.Cleanup(func() {
		_ = conn.Close()
		<-done
	})
	return conn
}

func TestUpdate_StreamsProgress(t *testing.T) {
	for _, fail := range []bool{false, true} {
		conn := dialSlowUpdate(t, &slowUpdate{fail: fail})
		receive, err := varlinkapi.Update().Send(t.Context(), conn, varlink.More)
		require.NoError(t, err)

		var partial []int64
		for {
			steps, flags, err := receive(t.Context())
			if fail && err != nil {
				var failed *varlinkapi.UpdateFailed
				require.ErrorAs(t, err, &failed)
				require.Equal(t, int64(1), failed.StepsCompleted)
				break
			}
			require.NoError(t, err)
			if flags&varlink.Continues == 0 {
				require.Equal(t, int64(2), steps)
				break
			}
			partial = append(partial, steps)
		}
		require.Equal(t, []int64{0, 1}, partial)
	}
}

func TestUpdate_SingleReplyWithoutMore(t *testing.T) {
	conn := dialSlowUpdate(t, &slowUpdate{})
	steps, err := varlinkapi.Update().Call(t.Context(), conn)
	require.NoError(t, err)
	require.Equal(t, int64(2), steps)
}
