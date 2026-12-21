package infraaction

import "testing"

func TestCounterDeltaMatchesSequentialUpdates(t *testing.T) {
	for initial := int64(0); initial <= 10; initial++ {
		for mask := 0; mask < 1<<10; mask++ {
			var d counterDelta
			want := initial
			for i := 0; i < 10; i++ {
				step := int64(-1)
				if mask&(1<<i) != 0 {
					step = 1
				}
				d = d.add(step)
				want = max(0, want+step)
				if got := max(initial+d.sum, d.floor); got != want {
					t.Fatalf("initial=%d sequence=%010b step=%d got=%d want=%d", initial, mask, i, got, want)
				}
			}
		}
	}
}
