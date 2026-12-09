package collector

import (
	"testing"

	"github.com/google/uuid"
)

func TestAssignOwnerConsistencyAndMinimalRebalance(t *testing.T) {
	collectors := []string{"col-1", "col-2", "col-3"}
	counts := map[string]int{}
	initial := make(map[uuid.UUID]string, 300)

	for i := 0; i < 300; i++ {
		id := uuid.New()
		owner := AssignOwner(id, collectors)
		if owner == "" {
			t.Fatal("expected non-empty owner")
		}
		counts[owner]++
		initial[id] = owner
	}

	// 验证分布相对均衡
	for _, cid := range collectors {
		if counts[cid] < 60 {
			t.Fatalf("skewed distribution for %s: %v", cid, counts)
		}
	}

	// 模拟 col-3 下线：原属 col-1 和 col-2 的服务器必须全部留在原地
	reduced := []string{"col-1", "col-2"}
	for id, prev := range initial {
		next := AssignOwner(id, reduced)
		if prev != "col-3" && next != prev {
			t.Fatalf("server %s moved unexpectedly from %s to %s", id, prev, next)
		}
	}
}
