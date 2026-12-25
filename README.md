# CloudflareScanner

用于测试 Cloudflare 节点接入速度的命令行工具:批量 TCPing 测延迟 → 选出优质节点 → 下载测速 → 输出报告。

## 功能特性

- 读取 `ip.txt`(IPv4 CIDR)与可选 `ip6.txt`(IPv6 CIDR),大段自动随机采样
- 并发 TCPing,统计接收率、平均/中位延迟
- 对优质候选节点**并行**下载测速,失败自动顺延下一个候选
- 支持综合评分 / 下载速度 / 延迟三种最终排序
- 输出 CSV、JSON 与控制台表格
- 完整 CLI 参数,可脚本化运行

## 编译

```bash
go build
```

## 用法

```
./CloudflareScanner [flags]
```

| 参数 | 默认值 | 说明 |
|---|---|---|
| `-routines` | 400 | TCPing 并发协程数(建议 ≤1000) |
| `-ping` | 10 | 每个 IP 的 TCPing 次数 |
| `-download` | 10 | 参与下载测速的节点数 |
| `-time` | 10s | 单节点下载测速时长 |
| `-download-routines` | 4 | 下载测速并发数 |
| `-max-candidates` | 0 | 下载测速候选上限(0=不限制) |
| `-ipv4` | ip.txt | IPv4 CIDR 文件 |
| `-ipv6` | ip6.txt | IPv6 CIDR 文件(不存在则跳过) |
| `-max-per-range` | 256 | 每个 CIDR 段最大采样 IP 数(0=默认 256) |
| `-out` | ./result | 输出文件前缀(无扩展名) |
| `-url` | https://speed.cloudflare.com/__down | 测速 URL(不含 query) |
| `-size` | 100000000 | 测速下载字节数 |
| `-sort` | score | 最终排序: speed \| score \| ping |
| `-formats` | csv,table | 输出格式,逗号分隔: csv,json,table |

## 示例

```bash
# 默认参数运行
./CloudflareScanner

# 高并发 + JSON/表格输出 + 按综合评分排序
./CloudflareScanner -routines 800 -ping 20 -download 20 -formats json,table -sort score

# 限制每段采样数,加速大段测试
./CloudflareScanner -max-per-range 128

# 启用 IPv6(需先准备 ip6.txt)
./CloudflareScanner -ipv6 ip6.txt
```

## 输出说明

`-out` 指定前缀,按 `-formats` 生成对应文件:

- `<前缀>.csv`:IP 地址、Ping 次数、成功次数、接收率、平均/中位延迟(ms)、下载速度(MB/s)
- `<前缀>.json`:同上字段的 JSON 数组
- 控制台表格:直接打印最终排名

## 排序策略

- `ping`:接收率优先,其次中位延迟
- `speed`:下载速度优先
- `score`(默认):综合评分 = 接收率 × 下载速度 / 中位延迟

## 注意事项

- 协程数请不要超过 1000,否则容易出现较大误差
- 下载测速会消耗流量(默认 10 节点 × 10 秒)
- `ip.txt` 每行一个 CIDR,支持 `#` 注释;无效行会告警并跳过
- 您可在 release 界面下载或编译运行

## 开发

```bash
go vet ./...          # 静态检查
go test ./... -v      # 单元测试
go build              # 编译
```

CI(GitHub Actions)在 push / PR 时自动执行 vet、test、build。
