package materia

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
)

func TestHoldDelay(t *testing.T) {
	want := map[int]time.Duration{1: time.Hour, 2: 2 * time.Hour, 5: 16 * time.Hour, 6: 24 * time.Hour, 1000: 24 * time.Hour}
	for attempts, delay := range want {
		assert.Equal(t, delay, holdDelay(attempts), "after %v attempts", attempts)
	}
}
