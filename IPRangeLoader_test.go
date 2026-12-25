package main

import (
	"math/rand"
	"net/netip"
	"os"
	"path/filepath"
	"testing"
)

func TestExpandPrefixFullExpand(t *testing.T) {
	prefix := netip.MustParsePrefix("192.0.2.0/30")
	addrs := expandPrefix(prefix, 256, rand.New(rand.NewSource(1)))
	if len(addrs) != 4 {
		t.Fatalf("/30 应展开为 4 个地址, got %d", len(addrs))
	}
	if addrs[0] != prefix.Masked().Addr() {
		t.Errorf("首个地址应为网络地址 %s, got %s", prefix.Masked().Addr(), addrs[0])
	}
	for _, a := range addrs {
		if !prefix.Contains(a) {
			t.Errorf("地址 %s 不在前缀 %s 内", a, prefix)
		}
	}
}

func TestExpandPrefixSampling(t *testing.T) {
	prefix := netip.MustParsePrefix("10.0.0.0/24")
	addrs := expandPrefix(prefix, 10, rand.New(rand.NewSource(42)))
	if len(addrs) != 10 {
		t.Fatalf("/24 采样应得 10 个, got %d", len(addrs))
	}
	seen := make(map[netip.Addr]bool, len(addrs))
	for _, a := range addrs {
		if !prefix.Contains(a) {
			t.Errorf("采样地址 %s 不在前缀 %s 内", a, prefix)
		}
		if seen[a] {
			t.Errorf("采样出现重复地址 %s", a)
		}
		seen[a] = true
	}
}

func TestExpandPrefixIPv6(t *testing.T) {
	// /126 共 4 个地址,全展开
	small := netip.MustParsePrefix("2001:db8::/126")
	addrs := expandPrefix(small, 256, rand.New(rand.NewSource(1)))
	if len(addrs) != 4 {
		t.Fatalf("IPv6 /126 应展开为 4 个地址, got %d", len(addrs))
	}
	for _, a := range addrs {
		if !small.Contains(a) || !a.Is6() {
			t.Errorf("地址 %s 不在 IPv6 前缀 %s 内", a, small)
		}
	}

	// /64 超大段,采样 8 个
	big := netip.MustParsePrefix("2001:db8::/64")
	sampled := expandPrefix(big, 8, rand.New(rand.NewSource(7)))
	if len(sampled) != 8 {
		t.Fatalf("IPv6 /64 采样应得 8 个, got %d", len(sampled))
	}
	seen := make(map[netip.Addr]bool, len(sampled))
	for _, a := range sampled {
		if !big.Contains(a) {
			t.Errorf("采样地址 %s 不在前缀 %s 内", a, big)
		}
		if seen[a] {
			t.Errorf("采样出现重复地址 %s", a)
		}
		seen[a] = true
	}
}

func TestDedupeAddrs(t *testing.T) {
	a := netip.MustParseAddr("1.1.1.1")
	b := netip.MustParseAddr("1.1.1.2")
	c := netip.MustParseAddr("2001:db8::1")
	got := dedupeAddrs([]netip.Addr{a, b, a, c, b, a})
	if len(got) != 3 {
		t.Fatalf("去重后应剩 3 个, got %d", len(got))
	}
	if got[0] != a || got[1] != b || got[2] != c {
		t.Errorf("去重应保持首次出现顺序: %v", got)
	}
}

func TestHostBitsOf(t *testing.T) {
	if got := hostBitsOf(netip.MustParsePrefix("10.0.0.0/24")); got != 8 {
		t.Errorf("IPv4 /24 主机位应为 8, got %d", got)
	}
	if got := hostBitsOf(netip.MustParsePrefix("2001:db8::/64")); got != 64 {
		t.Errorf("IPv6 /64 主机位应为 64, got %d", got)
	}
}

func TestAddrBigIntRoundTrip(t *testing.T) {
	for _, s := range []string{"1.2.3.4", "255.255.255.255", "0.0.0.1", "2001:db8::1", "::1"} {
		addr := netip.MustParseAddr(s)
		got := bigIntToAddr(addrToBigInt(addr), addr.Is4())
		if got != addr {
			t.Errorf("%s 往返转换不一致, got %s", addr, got)
		}
	}
}

func TestLoadIPsFromFile(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "ips.txt")
	content := "# 注释行\n\n192.0.2.0/30\nnot-a-valid-cidr\n2001:db8::/126\n"
	if err := os.WriteFile(path, []byte(content), 0644); err != nil {
		t.Fatalf("写入测试文件失败: %v", err)
	}
	ips, err := loadIPsFromFile(path, 256, rand.New(rand.NewSource(1)))
	if err != nil {
		t.Fatalf("加载失败: %v", err)
	}
	// /30 → 4 个, /126 → 4 个, 无效行与注释/空行被跳过
	if len(ips) != 8 {
		t.Fatalf("应加载 8 个 IP, got %d", len(ips))
	}
}

func TestLoadIPsFromFileMissing(t *testing.T) {
	_, err := loadIPsFromFile(filepath.Join(t.TempDir(), "nope.txt"), 256, rand.New(rand.NewSource(1)))
	if err == nil {
		t.Error("文件不存在时应返回错误")
	}
}
