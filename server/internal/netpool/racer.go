package netpool

import (
	"context"
	"net"
	"sort"
	"sync"
	"time"
)

const defaultProbeTimeout = 1800 * time.Millisecond

// ProbeResult 记录单次连通性探测的结果与耗时。
type ProbeResult struct {
	Endpoint string
	Latency  time.Duration
}

// RaceFastest 对候选端点池并发发起短超时 TCP 握手探测（Happy Eyeballs 竞速模式）：
// 首个成功建立 TCP 握手的端点立即胜出并取消其余探测协程，避免串行超时拖慢故障切换。
// 单端点时直接短路返回，避免无意义探测。
func RaceFastest(ctx context.Context, endpoints []string, probeTimeout time.Duration) (best string, latency time.Duration, ok bool) {
	clean := MergeEndpoints(endpoints)
	if len(clean) == 0 {
		return "", 0, false
	}
	if len(clean) == 1 {
		return clean[0], 0, true
	}
	if probeTimeout <= 0 {
		probeTimeout = defaultProbeTimeout
	}

	probeCtx, cancel := context.WithTimeout(ctx, probeTimeout)
	defer cancel()

	resultCh := make(chan ProbeResult, len(clean))
	var wg sync.WaitGroup
	dialer := &net.Dialer{Timeout: probeTimeout}

	for _, ep := range clean {
		addr := ExtractDialAddr(ep)
		if addr == "" {
			continue
		}
		wg.Add(1)
		go func(targetEP, dialAddr string) {
			defer wg.Done()
			start := time.Now()
			conn, err := dialer.DialContext(probeCtx, "tcp", dialAddr)
			if err != nil {
				return
			}
			_ = conn.Close()
			select {
			case resultCh <- ProbeResult{Endpoint: targetEP, Latency: time.Since(start)}:
			default:
			}
		}(ep, addr)
	}

	doneCh := make(chan struct{})
	go func() {
		wg.Wait()
		close(doneCh)
	}()

	select {
	case win := <-resultCh:
		cancel()
		return win.Endpoint, win.Latency, true
	case <-doneCh:
		select {
		case win := <-resultCh:
			return win.Endpoint, win.Latency, true
		default:
			return "", 0, false
		}
	case <-probeCtx.Done():
		select {
		case win := <-resultCh:
			return win.Endpoint, win.Latency, true
		default:
			return "", 0, false
		}
	}
}

// ProbeAllSorted 并发探测全部候选端点并按实测延迟升序返回全部可达端点（供引导选路或诊断展示）。
func ProbeAllSorted(ctx context.Context, endpoints []string, probeTimeout time.Duration) []ProbeResult {
	clean := MergeEndpoints(endpoints)
	if len(clean) == 0 {
		return nil
	}
	if probeTimeout <= 0 {
		probeTimeout = defaultProbeTimeout
	}

	probeCtx, cancel := context.WithTimeout(ctx, probeTimeout)
	defer cancel()

	var (
		mu   sync.Mutex
		hits = make([]ProbeResult, 0, len(clean))
		wg   sync.WaitGroup
	)
	dialer := &net.Dialer{Timeout: probeTimeout}

	for _, ep := range clean {
		addr := ExtractDialAddr(ep)
		if addr == "" {
			continue
		}
		wg.Add(1)
		go func(targetEP, dialAddr string) {
			defer wg.Done()
			start := time.Now()
			conn, err := dialer.DialContext(probeCtx, "tcp", dialAddr)
			if err != nil {
				return
			}
			_ = conn.Close()
			mu.Lock()
			hits = append(hits, ProbeResult{Endpoint: targetEP, Latency: time.Since(start)})
			mu.Unlock()
		}(ep, addr)
	}
	wg.Wait()

	sort.Slice(hits, func(i, j int) bool {
		if hits[i].Latency != hits[j].Latency {
			return hits[i].Latency < hits[j].Latency
		}
		return hits[i].Endpoint < hits[j].Endpoint
	})
	return hits
}
