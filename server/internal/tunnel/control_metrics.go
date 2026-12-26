package tunnel

import "sync/atomic"

// ControlTrafficStats 统计当前进程内部控制面隧道的累计收发流量与省流效果，
// 用于 /health 与心跳观测，便于排查内部服务通信是否异常膨胀。
type ControlTrafficStats struct {
	TxBytes          int64 `json:"tx_bytes"`           // 实际在线路发送的字节数（gzip 压缩后）
	RxBytes          int64 `json:"rx_bytes"`           // 实际在线路接收的字节数（gzip 解压前）
	RawTxBytes       int64 `json:"raw_tx_bytes"`       // 压缩前的原始 JSON 发送字节数
	CompressedCalls  int64 `json:"compressed_calls"`   // 命中 gzip 压缩发送的次数
	SkippedSnapshots int64 `json:"skipped_snapshots"`  // 因内容哈希一致而跳过推送的快照次数
}

var (
	ctrlTxBytes          atomic.Int64
	ctrlRxBytes          atomic.Int64
	ctrlRawTxBytes       atomic.Int64
	ctrlCompressedCalls  atomic.Int64
	ctrlSkippedSnapshots atomic.Int64
)

func recordControlTx(wireBytes, rawBytes int64, compressed bool) {
	if wireBytes > 0 {
		ctrlTxBytes.Add(wireBytes)
	}
	if rawBytes > 0 {
		ctrlRawTxBytes.Add(rawBytes)
	}
	if compressed {
		ctrlCompressedCalls.Add(1)
	}
}

func recordControlRx(wireBytes int64) {
	if wireBytes > 0 {
		ctrlRxBytes.Add(wireBytes)
	}
}

// RecordSkippedSnapshot 累加因内容未变化而直接跳过推送的边缘快照次数。
func RecordSkippedSnapshot() {
	ctrlSkippedSnapshots.Add(1)
}

// SnapshotControlTrafficStats 返回当前进程内部控制面累计流量快照。
func SnapshotControlTrafficStats() ControlTrafficStats {
	return ControlTrafficStats{
		TxBytes:          ctrlTxBytes.Load(),
		RxBytes:          ctrlRxBytes.Load(),
		RawTxBytes:       ctrlRawTxBytes.Load(),
		CompressedCalls:  ctrlCompressedCalls.Load(),
		SkippedSnapshots: ctrlSkippedSnapshots.Load(),
	}
}
