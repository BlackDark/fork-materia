package plan

import (
	"testing"

	"github.com/sergi/go-diff/diffmatchpatch"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"primamateria.systems/materia/pkg/actions"
	"primamateria.systems/materia/pkg/components"
)

func TestFingerprint_ChangesWithASecretValue(t *testing.T) {
	fingerprint := func(value string) string {
		p := NewPlan()
		require.NoError(t, p.Add(actions.Action{
			Todo:        actions.ActionUpdate,
			Parent:      "a",
			Target:      components.Resource{Path: "token", Parent: "a", Kind: components.ResourceTypePodmanSecret, Content: value},
			DiffContent: []diffmatchpatch.Diff{},
		}))
		return p.Fingerprint("a")
	}

	assert.NotEqual(t, fingerprint("wrong"), fingerprint("right"))
	assert.Equal(t, fingerprint("right"), fingerprint("right"))
}
