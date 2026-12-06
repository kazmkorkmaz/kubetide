package coord

import (
	"fmt"
	"testing"
)

func TestRendezvousSpreadsAndIsStable(t *testing.T) {
	nodes := []string{"a", "b", "c"}
	count := map[string]int{}
	owner := map[string]string{}
	for i := 0; i < 3000; i++ {
		k := fmt.Sprintf("cluster-%d", i)
		owner[k] = Rendezvous(k, nodes)
		count[owner[k]]++
	}
	for _, n := range nodes {
		if count[n] < 850 || count[n] > 1150 {
			t.Fatalf("uneven spread: %v", count)
		}
	}
	// a replica leaving only moves its own clusters
	moved := 0
	for k, o := range owner {
		if n := Rendezvous(k, []string{"a", "b"}); n != o {
			if o != "c" {
				t.Fatalf("%s moved from %s to %s although %s is still alive", k, o, n, o)
			}
			moved++
		}
	}
	if moved != count["c"] {
		t.Fatalf("moved %d, expected %d", moved, count["c"])
	}
}
