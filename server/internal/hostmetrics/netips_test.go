package hostmetrics

import "testing"

func TestIsVirtualOrContainerInterface(t *testing.T) {
	for _, virt := range []string{"lo", "docker0", "br-4aeaf6dbe60b", "veth1234", "cni0", "flannel.1", "kube-ipvs0", "virbr0"} {
		if !IsVirtualOrContainerInterface(virt) {
			t.Fatalf("虚拟网卡 %q 应当被过滤", virt)
		}
	}
	for _, keep := range []string{"eth0", "ens18", "enp3s0", "lanet", "wg0", "tailscale0", "bond0"} {
		if IsVirtualOrContainerInterface(keep) {
			t.Fatalf("物理/组网网卡 %q 不应被过滤", keep)
		}
	}
}
