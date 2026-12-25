package main

import (
	"context"
	"crypto/tls"
	"errors"
	"io"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"strconv"
	"sync"
	"time"

	"github.com/VividCortex/ewma"
	"github.com/cheggaaa/pb/v3"
)

// tcping 单次 TCP 连接测速,返回是否成功与延迟(ms)
func tcping(addr netip.Addr, port int, timeout time.Duration) (bool, float32) {
	startTime := time.Now()
	conn, err := net.DialTimeout("tcp", net.JoinHostPort(addr.String(), strconv.Itoa(port)), timeout)
	if err != nil {
		return false, 0
	}
	defer func() { _ = conn.Close() }()
	duration := float32(time.Since(startTime).Microseconds()) / 1000.0
	return true, duration
}

// checkConnection 探测 failCount 次,带退避,返回成功延迟列表
func checkConnection(addr netip.Addr, failCount int, cfg Config) []float32 {
	times := make([]float32, 0, failCount)
	for i := 0; i < failCount; i++ {
		ok, t := tcping(addr, cfg.TcpPort, cfg.TcpTimeout)
		if ok {
			times = append(times, t)
		}
		if i < failCount-1 && cfg.BackoffDuration > 0 {
			time.Sleep(cfg.BackoffDuration)
		}
	}
	return times
}

// tcpingHandler 单 IP 完整测试
// 返回: success, pingReceived(成功次数), pingTimes(成功延迟列表)
func tcpingHandler(addr netip.Addr, pingCount int, cfg Config, progressHandler func(delta int)) (bool, int, []float32) {
	probeCount := cfg.FailTime
	if probeCount > pingCount {
		probeCount = pingCount
	}
	probeTimes := checkConnection(addr, probeCount, cfg)
	progressHandler(probeCount) // 探测阶段实际尝试次数
	if len(probeTimes) == 0 {
		return false, 0, nil
	}
	times := make([]float32, 0, pingCount)
	times = append(times, probeTimes...)
	// 补足剩余次数(pingCount - probeCount)
	for i := probeCount; i < pingCount; i++ {
		ok, t := tcping(addr, cfg.TcpPort, cfg.TcpTimeout)
		progressHandler(1)
		if ok {
			times = append(times, t)
		}
	}
	return true, len(times), times
}

// handleProgressGenerator 创建进度回调(按实际尝试次数推进)
func handleProgressGenerator(bar *pb.ProgressBar) func(delta int) {
	return func(delta int) { bar.Add(delta) }
}

// runTcping 并发执行 TCPing
func (s *Scanner) runTcping(ips []netip.Addr) []CloudflareIPData {
	total := len(ips) * s.cfg.PingTime
	bar := pb.StartNew(total)
	defer bar.Finish()

	var wg sync.WaitGroup
	var mu sync.Mutex
	data := make([]CloudflareIPData, 0)
	control := make(chan struct{}, s.cfg.PingRoutine)
	ph := handleProgressGenerator(bar)

	for _, ip := range ips {
		wg.Add(1)
		control <- struct{}{}
		go func(ip netip.Addr) {
			defer wg.Done()
			defer func() { <-control }()
			ok, recv, times := tcpingHandler(ip, s.cfg.PingTime, s.cfg, ph)
			if !ok {
				return
			}
			d := CloudflareIPData{
				IP:           ip,
				PingCount:    s.cfg.PingTime,
				PingReceived: recv,
				PingTimes:    times,
			}
			d.Finalize()
			mu.Lock()
			data = append(data, d)
			mu.Unlock()
		}(ip)
	}
	wg.Wait()
	return data
}

// GetDialContextByAddr 返回绑定到指定 IP 的 DialContext,使 HTTP 请求经由该 Cloudflare 节点
func GetDialContextByAddr(addr netip.Addr, port int) func(ctx context.Context, network, address string) (net.Conn, error) {
	return func(ctx context.Context, network, address string) (net.Conn, error) {
		d := &net.Dialer{Timeout: 5 * time.Second}
		return d.DialContext(ctx, "tcp", net.JoinHostPort(addr.String(), strconv.Itoa(port)))
	}
}

// DownloadSpeedHandler 下载测速,返回是否成功与下载速度(B/s)
func DownloadSpeedHandler(addr netip.Addr, cfg Config) (bool, float32) {
	u, err := url.Parse(cfg.DownloadURL)
	if err != nil || u.Hostname() == "" {
		return false, 0
	}
	port := 443
	if u.Scheme == "http" {
		port = 80
	}
	if p := u.Port(); p != "" {
		if v, convErr := strconv.Atoi(p); convErr == nil {
			port = v
		}
	}
	transport := &http.Transport{
		DialContext: GetDialContextByAddr(addr, port),
		TLSClientConfig: &tls.Config{
			ServerName: u.Hostname(),
		},
	}
	defer transport.CloseIdleConnections()
	client := &http.Client{
		Transport: transport,
		Timeout:   cfg.DownloadTestTime + 5*time.Second, // 总超时保护
	}
	q := u.Query()
	q.Set("bytes", strconv.FormatInt(cfg.DownloadSize, 10))
	u.RawQuery = q.Encode()
	response, err := client.Get(u.String())
	if err != nil {
		return false, 0
	}
	defer func() { _ = response.Body.Close() }()
	if response.StatusCode != http.StatusOK {
		return false, 0
	}

	timeStart := time.Now()
	timeEnd := timeStart.Add(cfg.DownloadTestTime)
	contentLength := response.ContentLength
	buffer := make([]byte, 1024)
	var contentRead int64
	timeSlice := cfg.DownloadTestTime / 100
	if timeSlice <= 0 {
		timeSlice = time.Millisecond
	}
	var lastContentRead int64
	timeCounter := 1
	nextTime := timeStart.Add(timeSlice)
	e := ewma.NewMovingAverage()

	for contentLength != contentRead {
		currentTime := time.Now()
		if currentTime.After(nextTime) {
			timeCounter++
			nextTime = timeStart.Add(timeSlice * time.Duration(timeCounter))
			e.Add(float64(contentRead - lastContentRead))
			lastContentRead = contentRead
		}
		if currentTime.After(timeEnd) {
			break
		}
		n, readErr := response.Body.Read(buffer)
		contentRead += int64(n)
		if readErr != nil {
			if errors.Is(readErr, io.EOF) {
				e.Add(float64(contentRead-lastContentRead) / (float64(nextTime.Sub(currentTime)) / float64(timeSlice)))
			}
			break
		}
	}
	speed := float32(e.Value()) / (float32(cfg.DownloadTestTime.Seconds()) / 100)
	return true, speed
}

// runDownloads 并行下载测速,候选池失败时自动顺延,直到收集够 count 个成功结果或耗尽候选
func (s *Scanner) runDownloads(candidates []CloudflareIPData) []CloudflareIPData {
	if s.cfg.MaxCandidates > 0 && len(candidates) > s.cfg.MaxCandidates {
		candidates = candidates[:s.cfg.MaxCandidates]
	}
	bar := pb.StartNew(len(candidates))
	defer bar.Finish()

	var mu sync.Mutex
	var wg sync.WaitGroup
	sem := make(chan struct{}, s.cfg.DownloadRoutine)
	out := make([]CloudflareIPData, 0, s.cfg.DownloadTestCount)

	for i := 0; i < len(candidates); i++ {
		mu.Lock()
		done := len(out) >= s.cfg.DownloadTestCount
		mu.Unlock()
		if done {
			break
		}
		sem <- struct{}{}
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			defer func() { <-sem }()
			mu.Lock()
			full := len(out) >= s.cfg.DownloadTestCount
			mu.Unlock()
			if full {
				bar.Add(1)
				return
			}
			ok, speed := DownloadSpeedHandler(candidates[idx].IP, s.cfg)
			bar.Add(1)
			if !ok || speed <= 0 {
				return
			}
			mu.Lock()
			if len(out) < s.cfg.DownloadTestCount {
				d := candidates[idx]
				d.DownloadSpeed = speed
				out = append(out, d)
			}
			mu.Unlock()
		}(i)
	}
	wg.Wait()
	return out
}
