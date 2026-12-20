package resourcehistory

import "sync"

// 单机降级缓存按节点和时间双重设限，节点频繁增删也不会无限增长。
const maxNodes = 128

type ring struct {
	latest int64
	slots  [day]Point
}

type cache struct {
	mu    sync.RWMutex
	nodes map[string]*ring
}

func (c *cache) put(s sample) {
	c.mu.Lock()
	defer c.mu.Unlock()
	r := c.nodes[s.uid]
	if r == nil {
		if len(c.nodes) >= maxNodes {
			var oldest string
			for uid, other := range c.nodes {
				if oldest == "" || other.latest < c.nodes[oldest].latest {
					oldest = uid
				}
			}
			delete(c.nodes, oldest)
		}
		r = new(ring)
		c.nodes[s.uid] = r
	}
	i := s.point.Time / 60 % day
	if s.point.Time >= r.slots[i].Time {
		r.slots[i] = s.point
		r.latest = max(r.latest, s.point.Time)
	}
}

// 采样入库后其指标映射只读，读锁内仅复制所需槽位，返回给调用者前再复制命中的映射。
func (c *cache) snapshot(uid string, first int64, count int) []Point {
	c.mu.RLock()
	defer c.mu.RUnlock()
	if r := c.nodes[uid]; r != nil {
		points := make([]Point, count)
		for i := range points {
			points[i] = r.slots[(first+int64(i))%day]
		}
		return points
	}
	return nil
}
