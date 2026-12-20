package hostmetrics

import (
	"fmt"
	"syscall"
)

func filesystem(path string, out map[string]any) string {
	var st syscall.Statfs_t
	if syscall.Statfs(path, &st) == nil && st.Bsize > 0 {
		// Bfree 包括保留块，不把未使用的保留空间算作已用。
		block := uint64(st.Bsize)
		capacity("disk", uint64(st.Blocks)*block, uint64(st.Bfree)*block, uint64(st.Bavail)*block, out)
	}
	var info syscall.Stat_t
	if syscall.Stat(path, &info) != nil {
		return ""
	}
	// Linux 内核设备号编码。只选择挂载点对应的逻辑设备，不叠加下层物理盘或分区。
	dev := uint64(info.Dev)
	major := (dev>>8)&0xfff | (dev>>32)&0xfffff000
	minor := dev&0xff | (dev>>12)&0xffffff00
	if major == 0 {
		return ""
	}
	return fmt.Sprintf("%d:%d", major, minor)
}
