package main

import (
	"encoding/csv"
	"encoding/json"
	"net/netip"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func almostEqual(a, b float32) bool {
	d := a - b
	if d < 0 {
		d = -d
	}
	return d < 0.001
}

func TestConfigNormalize(t *testing.T) {
	// 零值配置全部钳制到安全默认
	cfg := Config{}
	cfg.normalize()
	if cfg.PingRoutine != 1 || cfg.DownloadRoutine != 1 {
		t.Errorf("并发数未钳制: routines=%d download-routines=%d", cfg.PingRoutine, cfg.DownloadRoutine)
	}
	if cfg.PingTime != 1 || cfg.FailTime != 1 || cfg.DownloadTestCount != 1 {
		t.Errorf("次数未钳制: ping=%d fail=%d download=%d", cfg.PingTime, cfg.FailTime, cfg.DownloadTestCount)
	}
	if cfg.MaxIPsPerRange != 256 {
		t.Errorf("MaxIPsPerRange 应为 256, got %d", cfg.MaxIPsPerRange)
	}
	if cfg.DownloadTestTime != 100*time.Millisecond {
		t.Errorf("DownloadTestTime 应为 100ms, got %s", cfg.DownloadTestTime)
	}
	if cfg.TcpTimeout != time.Second {
		t.Errorf("TcpTimeout 应为 1s, got %s", cfg.TcpTimeout)
	}
	if cfg.TcpPort != 443 {
		t.Errorf("TcpPort 应为 443, got %d", cfg.TcpPort)
	}

	// FailTime 不得超过 PingTime
	cfg = DefaultConfig()
	cfg.PingTime = 2
	cfg.FailTime = 4
	cfg.normalize()
	if cfg.FailTime != 2 {
		t.Errorf("FailTime 应被钳制为 PingTime(2), got %d", cfg.FailTime)
	}

	// 负数并发与越界端口
	cfg = DefaultConfig()
	cfg.PingRoutine = -5
	cfg.DownloadRoutine = -1
	cfg.TcpPort = 70000
	cfg.normalize()
	if cfg.PingRoutine != 1 || cfg.DownloadRoutine != 1 || cfg.TcpPort != 443 {
		t.Errorf("负数/越界参数未钳制: %+v", cfg)
	}

	// 合法配置不应被改动
	cfg = DefaultConfig()
	before := cfg
	cfg.normalize()
	if cfg.PingRoutine != before.PingRoutine || cfg.PingTime != before.PingTime ||
		cfg.FailTime != before.FailTime || cfg.DownloadTestTime != before.DownloadTestTime {
		t.Errorf("合法配置被意外修改: before=%+v after=%+v", before, cfg)
	}
}

func TestRecvRate(t *testing.T) {
	d := CloudflareIPData{PingCount: 10, PingReceived: 5}
	if !almostEqual(d.RecvRate(), 0.5) {
		t.Errorf("RecvRate 应为 0.5, got %v", d.RecvRate())
	}
	// PingCount=0 不得除零
	zero := CloudflareIPData{}
	if zero.RecvRate() != 0 {
		t.Errorf("PingCount=0 时 RecvRate 应为 0, got %v", zero.RecvRate())
	}
}

func TestFinalize(t *testing.T) {
	cases := []struct {
		name     string
		times    []float32
		avg, med float32
	}{
		{"奇数个", []float32{10, 30, 20}, 20, 20},
		{"偶数个", []float32{10, 20}, 15, 15},
		{"单个", []float32{7}, 7, 7},
		{"乱序偶数个", []float32{40, 10, 30, 20}, 25, 25},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			d := CloudflareIPData{PingTimes: tc.times}
			d.Finalize()
			if !almostEqual(d.AvgPingTime, tc.avg) {
				t.Errorf("AvgPingTime 应为 %v, got %v", tc.avg, d.AvgPingTime)
			}
			if !almostEqual(d.MedPingTime, tc.med) {
				t.Errorf("MedPingTime 应为 %v, got %v", tc.med, d.MedPingTime)
			}
		})
	}

	// 空数据不 panic 且保持 0
	empty := CloudflareIPData{}
	empty.Finalize()
	if empty.AvgPingTime != 0 || empty.MedPingTime != 0 {
		t.Errorf("空数据应为 0, got avg=%v med=%v", empty.AvgPingTime, empty.MedPingTime)
	}
}

func TestDownloadSpeedMBps(t *testing.T) {
	d := CloudflareIPData{DownloadSpeed: 2 * 1024 * 1024}
	if !almostEqual(d.DownloadSpeedMBps(), 2) {
		t.Errorf("DownloadSpeedMBps 应为 2, got %v", d.DownloadSpeedMBps())
	}
}

func TestSortByPing(t *testing.T) {
	data := CloudflareIPDataSet{
		{PingCount: 10, PingReceived: 5, MedPingTime: 10},  // 接收率 0.5
		{PingCount: 10, PingReceived: 10, MedPingTime: 50}, // 接收率 1.0, 延迟 50
		{PingCount: 10, PingReceived: 10, MedPingTime: 30}, // 接收率 1.0, 延迟 30
	}
	data.SortByPing()
	// 期望: 接收率 1.0 且延迟 30 → 接收率 1.0 延迟 50 → 接收率 0.5
	if data[0].MedPingTime != 30 || data[1].MedPingTime != 50 || data[2].PingReceived != 5 {
		t.Errorf("SortByPing 顺序错误: %+v", data)
	}
}

func TestSortBySpeed(t *testing.T) {
	data := CloudflareIPDataSet{
		{DownloadSpeed: 100},
		{DownloadSpeed: 300},
		{DownloadSpeed: 200},
	}
	data.SortBySpeed()
	if data[0].DownloadSpeed != 300 || data[1].DownloadSpeed != 200 || data[2].DownloadSpeed != 100 {
		t.Errorf("SortBySpeed 顺序错误: %+v", data)
	}
}

func TestSortByScore(t *testing.T) {
	data := CloudflareIPDataSet{
		{PingCount: 10, PingReceived: 10, DownloadSpeed: 1000, MedPingTime: 100}, // score 10
		{PingCount: 10, PingReceived: 10, DownloadSpeed: 500, MedPingTime: 10},   // score 50
		{PingCount: 10, PingReceived: 5, DownloadSpeed: 2000, MedPingTime: 50},   // score 20
	}
	data.SortByScore()
	if data[0].DownloadSpeed != 500 || data[1].DownloadSpeed != 2000 || data[2].DownloadSpeed != 1000 {
		t.Errorf("SortByScore 顺序错误: %+v", data)
	}
}

func TestExportCsv(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "result.csv")
	data := []CloudflareIPData{{
		IP:            netip.MustParseAddr("1.2.3.4"),
		PingCount:     10,
		PingReceived:  8,
		AvgPingTime:   12.5,
		MedPingTime:   11.0,
		DownloadSpeed: 1024 * 1024,
	}}
	if err := ExportCsv(path, data); err != nil {
		t.Fatalf("ExportCsv 失败: %v", err)
	}
	f, err := os.Open(path)
	if err != nil {
		t.Fatalf("打开导出文件失败: %v", err)
	}
	defer f.Close()
	rows, err := csv.NewReader(f).ReadAll()
	if err != nil {
		t.Fatalf("解析 CSV 失败: %v", err)
	}
	if len(rows) != 2 {
		t.Fatalf("应有表头+1行数据, got %d 行", len(rows))
	}
	if rows[0][0] != "IP Address" {
		t.Errorf("表头错误: %v", rows[0])
	}
	if rows[1][0] != "1.2.3.4" || rows[1][1] != "10" || rows[1][2] != "8" {
		t.Errorf("数据行错误: %v", rows[1])
	}
	if rows[1][3] != "0.8000" || rows[1][4] != "12.5000" || rows[1][6] != "1.0000" {
		t.Errorf("数值列格式错误: %v", rows[1])
	}
}

func TestExportJSON(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "result.json")
	data := []CloudflareIPData{{
		IP:            netip.MustParseAddr("1.2.3.4"),
		PingCount:     10,
		PingReceived:  10,
		AvgPingTime:   5,
		MedPingTime:   5,
		DownloadSpeed: 1024 * 1024,
	}}
	if err := ExportJSON(path, data); err != nil {
		t.Fatalf("ExportJSON 失败: %v", err)
	}
	buf, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("读取导出文件失败: %v", err)
	}
	var items []struct {
		IP           string  `json:"ip"`
		PingCount    int     `json:"ping_count"`
		PingReceived int     `json:"ping_received"`
		RecvRate     float32 `json:"recv_rate"`
		DownloadMBps float32 `json:"download_mbps"`
	}
	if err := json.Unmarshal(buf, &items); err != nil {
		t.Fatalf("解析 JSON 失败: %v", err)
	}
	if len(items) != 1 {
		t.Fatalf("应有 1 条记录, got %d", len(items))
	}
	if items[0].IP != "1.2.3.4" || items[0].PingCount != 10 || items[0].PingReceived != 10 {
		t.Errorf("JSON 字段错误: %+v", items[0])
	}
	if !almostEqual(items[0].RecvRate, 1) || !almostEqual(items[0].DownloadMBps, 1) {
		t.Errorf("JSON 数值错误: %+v", items[0])
	}
}
