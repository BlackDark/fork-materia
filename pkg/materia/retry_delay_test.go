package materia

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
)

func TestRetryDelay(t *testing.T) {
	want := map[int]time.Duration{1: 0, 2: 5 * time.Minute, 3: 10 * time.Minute, 5: 40 * time.Minute, 6: time.Hour, 1000: time.Hour}
	for attempts, delay := range want {
		assert.Equal(t, delay, retryDelay(attempts), "after %v attempts", attempts)
	}
}
