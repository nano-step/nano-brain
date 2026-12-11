package watcher

import (
	"testing"
	"time"
)

func TestExpressBackfillDelayGrowsAndCaps(t *testing.T) {
	oldBase, oldMax := expressBackfillRetry, expressBackfillMax
	expressBackfillRetry, expressBackfillMax = time.Minute, time.Hour
	t.Cleanup(func() { expressBackfillRetry, expressBackfillMax = oldBase, oldMax })

	want := []time.Duration{time.Minute, 2 * time.Minute, 4 * time.Minute, 8 * time.Minute, 16 * time.Minute, 32 * time.Minute, time.Hour, time.Hour}
	for i, w := range want {
		if got := expressBackfillDelay(i + 1); got != w {
			t.Errorf("delay after %d failures = %v, want %v", i+1, got, w)
		}
	}
}
