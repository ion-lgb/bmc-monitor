package collector

import (
	"hash/fnv"
	"sort"

	"github.com/google/uuid"
)

// AssignOwner 使用 Rendezvous（最高随机权重）哈希将 serverID 稳定分配给同 Zone 中的一个在线 Collector。
// 某个 Collector 扩缩容或宕机时，仅迁移最小必要比例的服务器，避免全局震荡。
func AssignOwner(serverID uuid.UUID, collectorIDs []string) string {
	if len(collectorIDs) == 0 {
		return ""
	}
	sorted := append([]string(nil), collectorIDs...)
	sort.Strings(sorted)

	var (
		bestID    string
		bestScore uint64
		first     = true
	)
	key := serverID.String()
	for _, cid := range sorted {
		score := rendezvousHash(key, cid)
		if first || score > bestScore {
			bestID = cid
			bestScore = score
			first = false
		}
	}
	return bestID
}

func rendezvousHash(serverKey, collectorID string) uint64 {
	h := fnv.New64a()
	_, _ = h.Write([]byte(serverKey))
	_, _ = h.Write([]byte("|"))
	_, _ = h.Write([]byte(collectorID))
	return h.Sum64()
}
