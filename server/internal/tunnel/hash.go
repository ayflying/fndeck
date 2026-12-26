package tunnel

import "hash/fnv"

// HashString64 计算字符串的 64 位 FNV-1a 哈希值，供边缘网关跨节点与 Agent 同机多副本一致性哈希共用。
func HashString64(s string) uint64 {
	h := fnv.New64a()
	_, _ = h.Write([]byte(s))
	return h.Sum64()
}

// JumpConsistentHash 实现 Google Jump Consistent Hash 算法：
// O(ln N) 时间、零额外内存、节点或副本增删时仅迁移 1/N 的房间键，保证跨机与同机多副本房间极高命中稳定性。
func JumpConsistentHash(key uint64, numBuckets int) int {
	if numBuckets <= 1 {
		return 0
	}
	var b int64 = -1
	var j int64
	for j < int64(numBuckets) {
		b = j
		key = key*2862933555777941757 + 1
		j = int64(float64(b+1) * (float64(int64(1)<<31) / float64((key>>33)+1)))
	}
	return int(b)
}
