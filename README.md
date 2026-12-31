<p align="center">
  <picture>
    <source media="(prefers-color-scheme: dark)" srcset="assets/ShoalStack-Dark.svg">
    <img src="assets/ShoalStack-Light.svg" width="132" alt="ShoalStack">
  </picture>
</p>

# ShoalStack

ShoalStack 是一个面向 Linux 实验环境的轻量云控制平台。使用 Go 实现 API、项目授权、配额与调度。TypeScript 控制台随服务一起编译发布。无需外部数据库、KVM 或现有的 OpenStack 集群。

![云主机控制台，显示三台不同状态的真实实例](docs/instances.png)

[串口中的 Linux 启动和 uname 输出](docs/console.png) · [移动端实例列表](docs/mobile.png) · [图标预览](ShoalStack-Preview.png)

## 运行三层系统
[使用 Debian 云镜像验证 SSH、DHCP 和持久化系统盘](docs/cloud-instance.md)

本仓库采用 Git SHA-256 对象格式，请使用支持此格式的新版 Git（已验证 Git 2.56.1）。宿主要求为小端 Linux、Go 1.23 或更新版本、支持 C++20 的编译器、GNU Make、Bash、Node.js 22 和 npm。推荐以普通用户运行。首次编译前端需要访问 npm。本地演示使用 Unix 套接字和回环地址。

将三个项目的 main 分支克隆到同一目录。

```bash
git clone https://github.com/sinxy-sai/MinnowVM.git
git clone https://github.com/sinxy-sai/ReefVirt.git
git clone https://github.com/sinxy-sai/ShoalStack.git
cd ShoalStack
make demo
```

在第二个终端，进入同一 `ShoalStack` 目录并读取初次启动时生成的本机管理员令牌。

```bash
cat state/control/admin.token
```

打开 [本地控制台](http://127.0.0.1:3000)，粘贴令牌。令牌仅应在本机使用，请勿提交到 Git 或发进聊天。运行 `LISTEN=127.0.0.1:3300 make demo` 可以切换本地端口。

1. 进入「云主机」，创建名为 `coral-01` 的实例，选择 `harbor.bin`、`t1.nano` 和网络 `lagoon`。
2. 点击终端图标。输入 `hello #`，Harbor 会回显文本和启动计数的个位数。
3. 在同一项目、同一节点和同一网络创建第二台实例。给第一台发送 `@`，第二台的串口应出现 `[network] ping`。
4. 打开实例详情，强制关机后创建磁盘快照。再次启动，确认 `#` 的计数递增。关机恢复快照后再启动，计数会从快照时的值继续。

在第一个终端按 Ctrl+C 停止两项服务及其客机。定义与磁盘保存在 `state/reef`，项目记录与密钥保存在 `state/control`。再次启动时，已有实例处于关机状态。`make demo` 会更新内置的 `state/images/harbor.bin`。

### 可选的 Linux 客机

```bash
make linux
```

该命令通过 curl 下载 [上游 Linux 6.1.14 RV32 NOMMU 测试镜像](https://github.com/cnlohr/mini-rv32ima-images)，验证压缩包和内核的 SHA-256，再用 unzip 安装到 `state/images/linux-6_1.linux`。仓库不含该镜像。运行中的节点会在下次刷新时发现它。

选择这个镜像和 `t1.small` 规格启动，等串口出现 `~ #`，输入 `uname -a`。测试结果包含 `6.1.14` 和 `riscv32 GNU/Linux`。此测试内核通过内置 initramfs 直接启动 shell，未安装本项目的 MMIO 磁盘和网络驱动。验证这两类设备请用 Harbor。

## 分层与调度

| 组件 | 职责 |
| --- | --- |
| ShoalStack | 提供中文控制台、Bearer 令牌、项目与配额、镜像目录、实例规格、节点选择和最近 200 条管理操作记录 |
| [ReefVirt](https://github.com/sinxy-sai/ReefVirt) | 每个节点管理一个私有 Unix 套接字、虚拟机定义、进程、端口、原始数据盘和离线快照 |
| [MinnowVM](https://github.com/sinxy-sai/MinnowVM) | 自研 RV32IMA 解释器、UART、CLINT、磁盘和网卡，也可启动 QEMU x86_64 客机 |

平台按镜像、可用运行槽位、空闲内存及磁盘过滤节点，再选择分配后内存占用比例最低的节点。节点状态并发读取，创建请求在单控制进程内串行预留资源。节点明确拒绝启动时尝试移除本次新建的定义，未得到确定回复时保留数据盘供核查，ReefVirt 拒绝移除活动实例。节点离线时仍可查看在线节点，平台保留已知的离线配额，清单不全时暂停创建，快照操作要求所有节点在线。

每个定义占用一份项目实例和内存配额，关机后仍计入。每张快照占用一份完整的磁盘额度。宿主只为运行和暂停的实例保留计算容量。RV32 为 1 vCPU，t1.x86 为 2 vCPU。

### 单独部署控制平面

```bash
make
bin/shoalstack -listen 127.0.0.1:3000 -state state/control \
  -host reef-01=/srv/reef-01/reef.sock \
  -host reef-02=/srv/reef-02/reef.sock
```

每个 `-host` 都应指向已运行的独立 ReefVirt 服务。两个服务可在一台机器上运行，使用不同的私有状态目录。虚拟网络默认限定在本地。启用共享交换网络后，同项目和同网络名的实例可跨节点互通。请为不同内容的镜像使用不同文件名。

管理员可导入最大 64 MiB 的可信内核或最大 64 GiB 的系统盘镜像、创建项目、生成或轮换项目令牌，也可删除已清空的非默认项目。项目令牌只在生成时展示一次，服务端只保存其摘要。控制台把当前令牌保存在当前标签页的 sessionStorage，退出登录时清除。节点镜像目录对项目共享。请勿在镜像中放置凭据。

## HTTP API

```bash
key=$(cat state/control/admin.token)
curl -fsS -H "Authorization: Bearer $key" http://127.0.0.1:3000/api/v1/overview
curl -fsS -H "Authorization: Bearer $key" -H 'Content-Type: application/json' \
  -d '{"project":"default","name":"reef-lab","flavor":"t1.small","image":"harbor.bin","network":"lagoon"}' \
  http://127.0.0.1:3000/api/v1/instances
```

| 方法与路径（前缀 `/api/v1`） | 行为 |
| --- | --- |
| `GET /overview` | 返回令牌可见的项目、节点镜像、实例、规格及操作记录 |
| `POST /projects` | 管理员创建项目。请求体示例 `{"name":"lab","limit":4,"memoryMiB":256,"storageMiB":128}` |
| `POST /projects/{name}/rotate` | 生成新项目令牌，立即撤销旧令牌 |
| `DELETE /projects/{name}` | 删除空项目 |
| `PUT /images/{host}/{name}` | 管理员以原始文件内容上传镜像，指定 Content-Length，返回摘要，拒绝同名覆盖 |
| `POST /instances` | 创建并启动实例，返回 ID。客机就绪以串口输出为准 |
| `POST /instances/{id}/{action}` | `start`、`pause`、`resume`、`restart`、`stop`、`snapshot`、`restore`、`discard-snapshot` |
| `GET /instances/{id}/console` | 读取最后 64 KiB 串口输出 |
| `POST /instances/{id}/console` | 发送一次输入，例如 `{"text":"uname -a\r"}` |
| `DELETE /instances/{id}` | 仅删除非活动实例，连同其磁盘和快照 |

## 验证与边界

```bash
make test
make integration
make linux
SHOAL_TEST_LINUX=1 make integration
```

`make test` 执行 TypeScript 构建、Go 静态检查、竞态检测，以及调度、配额并发、令牌轮换和失败回滚测试。`make integration` 使用临时状态目录和真实的下层进程，测试项目隔离、快照恢复、生命周期和串口。最后一条命令额外在 Linux 客机执行 `uname -a`。CI 固定到此次验收所用的两个下层提交。

当前版本适用于可信实验环境。控制面通过本地 Unix 套接字或双向 TLS 访问代理，同一时间由一个进程负责写入。使用前请考虑以下限制。

- 项目授权限制 API 访问。客机进程与服务以同一 Linux 用户运行，未针对恶意镜像加固。请勿直接暴露到公网。
- 没有 OpenStack API、libvirt ABI 或 QEMU 参数兼容保证，可接入已挂载的 NFS 或 CephFS 存储池。
- stop 和 restart 会强制结束进程，x86 可使用 shutdown 请求正常关机，快照仅保留实例盘。应用需在操作前完成写入。磁盘配额按逻辑容量统计，管理员需另行监控宿主机的物理剩余空间。

### 节点与快照操作

创建请求可以传入 `"host":"reef-01"`，只使用指定节点。节点不可用、容量不足或缺少镜像时会拒绝请求。省略该字段或使用空字符串沿用自动调度。页面按项目、网络名和交换网络标识统计网络，未启用互联的节点单独统计，点击「在此网络创建」可直接选择相同节点和网络。

实例关机后可在详情里选择「删除快照」，对应 `POST /api/v1/instances/{id}/discard-snapshot`。该操作删除快照并释放相应项目和节点额度，不删除实例或当前磁盘。需要 ReefVirt 的快照回收接口和 MinnowVM 0.3 的启动握手。若没有收到确定的启动回复，请按错误消息中的节点与 ID 检查现有资源。

### x86 Linux 和可换挂云硬盘

节点传入 `-qemu /usr/bin/qemu-system-x86_64` 后可导入同名 .x86 内核与 .initrd，控制台会自动选择 2 核、256 MiB 的 t1.x86。用 MinnowVM 的 scripts/x86-images.sh 生成镜像到 state/images 后可用 `TEST_QEMU=/usr/bin/qemu-system-x86_64 make demo`。测试可另指定 `X86_IMAGES=/绝对路径/images` 并改用 make integration。x86 使用 QEMU 的 MMU、VirtIO 网卡与块设备，默认优先 KVM，失败回退 TCG。

在「云硬盘」创建按节点存放的独立卷。仅同项目、同节点的实例可挂载。RV32 限停机挂载一块，x86 最多八块并支持在线热插拔。卷按容量计入配额，独立保留，实例快照只保存实例盘。切换实例前须先让客机刷盘，再关机、卸载。

- POST /api/v1/volumes 接受 `{"name":"data","project":"default","host":"reef-01","diskMiB":16}`。
- POST /api/v1/volumes/{id}/attach 、detach、hot-attach 或 hot-detach 接受 `{"instance":"vm-..."}`。
- GET /api/v1/overview 返回 volumes。DELETE /api/v1/volumes/{id} 永久删除未挂载卷。

### 迁移、自动恢复和控制进程主备

使用 `SHOAL_TWO_NODES=1 TEST_QEMU=/usr/bin/qemu-system-x86_64 make demo` 可在本机拉起两个代理。实例详情提供恢复策略和迁移入口，也可向 /api/v1/instances/{id}/migrate POST `{"host":"reef-02"}`。控制面只接受已配置的节点名称。迁移限同一文件系统内的同级代理目录，需兼容的 QEMU、相同镜像、相同加速器和运行中的 x86 客机。先卸载节点本地卷。交接时短暂停机，不保留旧串口历史及已有转发连接。

对实例 POST enable-recovery 或 disable-recovery，选择是否在代理重启或客机进程异常退出后从磁盘重启。主动关机不会被拉起。在线迁移保留内存，与崩溃重启不同。

在同一台 Linux 主机上可用相同的 -state、-host 和 -listen 参数启动两个控制进程，第二个附加 `-standby`。备进程等待独占锁，接管时重新加载项目和令牌，并绑定原地址。两个都加 -standby 时由先拿到锁的进程接管。仅防单个进程失效，不提供跨机器仲裁、磁盘复制和宿主故障容灾。make integration 会终止临时主进程并验证原项目令牌能通过备进程继续使用。

### 项目网络、安全组与弹性 IP

```bash
SHOAL_TWO_NODES=1 SHOAL_FLOATING_IPS=127.0.0.2,127.0.0.3 \
  TEST_QEMU=/usr/bin/qemu-system-x86_64 make demo
```

双节点演示自动建立本机共享交换网络。两台 x86 Linux 可分别执行 `ip addr add 192.168.91.1/24 dev eth0` 和 `ip addr add 192.168.91.2/24 dev eth0`，再用 ping 验证。另一种方式是给各 ReefVirt 节点配置双向认证的 TLS 网络，详见 ReefVirt 的 -mesh 说明。这只扩展数据网络，控制面仍需能访问各代理的 Unix 套接字。

弹性 IP 从管理员通过 `-floating-ips` 预留给平台的宿主 IPv4 地址中分配。默认没有可用地址，示例仅在本机回环网段生效。控制台先在「安全组」创建 web，填入 `tcp 18080 8080`，然后在「弹性 IP」分配并绑定到 x86 实例和 web 组。示例客机的 eth1 已配置 10.0.2.15。启动 httpd 监听 8080 后可在本机访问 http://127.0.0.2:18080/ 。解绑后停止接受新连接，可把地址换绑到另一实例。

- POST /api/v1/security-groups 接受 `{"project":"default","name":"web","rules":[{"protocol":"tcp","port":18080,"guestPort":8080}]}`。DELETE /api/v1/security-groups/{project}/{name} 删除未绑定的组。
- POST /api/v1/floating-ips 接受 `{"project":"default"}`。DELETE /api/v1/floating-ips/{ip} 释放未绑定的地址。
- POST /api/v1/instances/{id}/associate 接受 `{"ip":"127.0.0.2","group":"web"}`。POST /api/v1/instances/{id}/disassociate 解绑。

安全组仅过滤弹性 IP 的 TCP/UDP 新入站端口，空规则默认拒绝。每组最多 16 条，宿主端口从 1024 开始。规则允许所有能到达该地址的来源。更改规则时可新建组，解绑再绑定。未实现公网路由宣告、来源网段过滤、项目内网防火墙或出站策略。请只使用授权给平台的地址和端口，并以宿主防火墙限制来源。

## 云镜像与规格

更新 ReefVirt 及 MinnowVM 后，管理员可在镜像页上传有版本号的可信独立磁盘（例如 ubuntu-2404-v1.qcow2、.raw）或 .iso，单文件上限 64 GiB。同名文件不会覆盖，在目标节点逐一上传并比对返回的 SHA-256。内核文件上限仍为 64 MiB。安装完成后停机 POST /api/v1/instances/{id}/eject。

在镜像页新增规格，或由管理员 POST /api/v1/flavors 提交 `{"name":"standard.x86","cpus":4,"memoryMiB":8192,"diskMiB":102400}`。GET 同路径查看，DELETE /api/v1/flavors/standard.x86 删除自定义规格，不改变已创建实例。请相应提高项目及节点容量。

## NoCloud 与 SSH

创建 x86 实例时可填 sshKey（单行 OpenSSH 公钥）、userData（例如以 #cloud-config 开头的 YAML）、networkConfig（可选的 cloud-init 网络配置）和 uefi（布尔值）。需节点安装 genisoimage 和支持 NoCloud 的云镜像。种子光盘会向客机提供实例 ID、主机名、公钥和初始化数据。默认在第二张网卡使用 DHCP，可配合浮动 IP 映射 SSH 端口。严禁上传私钥。项目令牌可访问 GET /api/v1/instances/{id}/metadata，返回非敏感字段。客机从本地光盘读取元数据，无需开放跨租户 HTTP 接口。

新版 ReefVirt 还支持 POST 实例操作 shutdown（请求关机）、guest-ping、guest-os、guest-network。查询客机需节点和客机启用代理。

## 跨主机调度

控制器添加 `-nodes /etc/shoal/nodes.json`，按 ReefVirt 管理 CA 签发带 controller DNS SAN 和客户端用途的证书。

```json
{"ca":"/etc/shoal/ca.pem","cert":"/etc/shoal/client.pem","key":"/etc/shoal/key.pem","nodes":{"node1":"10.0.0.1:9443","node2":"10.0.0.2:9443"}}
```

每 15 秒及请求时核对节点身份与清单，按可用容量放置。离线节点不参与调度，最近一次清单保留配额，首次启动时清单不齐会拒绝创建。单一控制器负责资源写入，勿在节点离线时手动改动资源。不会自动复制或疏散失联客机。

## VPC 子网与 DHCP

POST /api/v1/subnets 提交 `{"project":"default","vpc":"prod","name":"app","cidr":"192.168.8.0/24"}`，同 VPC 拒绝重叠地址。子网名在项目内唯一，创建 x86 实例时将 network 设为 app。GET /api/v1/subnets 查询子网与固定租约，删除空子网用 DELETE /api/v1/subnets/default/app。可指定 gateway 为首个主机地址及 dns IPv4 地址，需自行启用相应网关与 DNS 服务。

DHCP 服务使用 `-dhcp-fabric /absolute/private/fabric` 接入本地 ReefVirt -fabric，按项目、网络及网卡地址返回固定租约。普通 TLS mesh 不会将远程广播转发到本地 fabric。客机需开启 DHCP。若创建响应丢失，会保留地址以防冲突，核实节点状态后再回收。

## Linux 子网路由与 NAT

每个需要路由的子网使用独立网络命名空间、专用上联、已创建且关闭的 TAP，启用该命名空间的 IPv4 转发。为子网指定首个主机地址作 gateway。按 docs/router.json 配置同名项目、网络和 CIDR。执行 `bin/shoal-router -config docs/router.json` 查看 nftables 规则。仅在准备好的网关命名空间内用 CAP_NET_ADMIN 添加 `-apply -fabric /path/to/fabric`，依赖 ip、nft 和 /dev/net/tun。每次启动将原子替换专用 shoal_TAP 表。停机清理命名空间及旧套接字后再重启。

规则按进出方向、源和目标网段、TCP/UDP 目的端口或 ICMP 放行，未匹配的新路由流量默认拒绝。路由策略不检查同子网二层流量。浮动 IP 继续走独立的 QEMU 端口映射路径。务必限制管理面访问，勿对不可信租户开放此实验性网络。

## 用户与角色

管理员 POST /api/v1/users，正文 `{"name":"lin","project":"default","role":"compute"}`，仅创建时返回一次令牌。可用 expires 指定 Unix 到期秒数，默认一天，最长 90 天。GET /api/v1/users 列出用户，DELETE /api/v1/users/lin 立即撤销，改换角色时重新签发。GET /api/v1/me 查询自身身份。viewer 可读项目资源但不能读取串口，compute 另可创建与启停虚拟机，operator 拥有原项目令牌权限。原管理员和项目令牌仍有效，用户令牌按角色及项目双重授权。

## 分布式控制面

可选 `-etcd https://etcd-gateway:2379 -cluster prod` 使用 etcd v3 JSON gateway。设置 SHOAL_ETCD_CA、SHOAL_ETCD_CERT、SHOAL_ETCD_KEY 文件路径，授权专用前缀 /shoal/prod/。仅本机回环允许 HTTP。每台控制器需预置相同的私有 admin.token，使用一致的节点与地址池配置、不同的本地状态目录，对外使用健康检查负载均衡器。空命名空间会新建默认项目，不会自动导入本地 state.json。

备机增加 -standby。选主用 15 秒租约，每 4 秒刷新；写注册表时由事务核对所有权。丢失租约停止服务，备机重新加载状态。状态为单个 JSON 值，受 etcd 请求大小限制。需管理员维护 etcd 法定多数与备份。节点已执行的在途操作不能由数据库事务撤销，切换时应核对实例清单。

## 监控、告警与审计

管理员 GET /api/v1/monitoring 获取最近 2048 条节点采样、当前告警和最近 500 条审计记录。每 15 秒采集运行数、分配的内存/磁盘及实例累计 CPU、网络计数。节点离线、实例错误、资源分配达到 90% 会触发告警，解除时记录恢复事件。API 变更、失败及串口访问记录操作者、范围、路径和响应码，不记录请求正文、查询参数或凭据头。

本地 metrics.ndjson、alerts.ndjson、audit.ndjson 各保留当前 16 MiB 和上一个轮转文件。进程重启后内存窗口重新积累。跨机检索和通知可由日志采集器读取各控制器日志。

## HTTP / TCP 负载均衡与弹性伸缩

管理员通过 `-services /etc/shoal/services.json` 配置专用实例池。例如以下两台实例已预先创建，并有固定地址和端口。

```json
[{"name":"app","project":"default","listen":"127.0.0.1:9000","protocol":"http","min":1,"target":20,
"members":[{"id":"vm-a","address":"192.168.8.2:80"},{"id":"vm-b","address":"192.168.8.3:80"}]}]
```

协议支持 http 或 tcp。每 15 秒检查运行状态及 TCP 连通性，轮询健康后端。并发请求数或连接数达到运行台数乘 target 时启动一台已关机成员。连续四次低负载且高于 min 时摘除空闲 x86 成员并请求正常关机，操作冷却一分钟。仅管理明确登记的专用成员，不自动创建、删除或强制中断实例。ACPI 无响应时检查客机并人工完成关机。GET /api/v1/services 查看当前健康数和并发数。入口 TLS 由上游网关负责。

## 用量账单与编排

管理员 PUT /api/v1/rates 设置 `{"vcpuMicroPerHour":20000,"ramGiBMicroPerHour":5000,"diskGiBMicroPerHour":100}`。默认费率为零，单位由运营方约定，按百万分之一单位计。GET /api/v1/billing 读取当前费率与按项目、UTC 月份汇总的估算账单。每 15 秒按采样时的运行/暂停实例和分配的磁盘（含检查点和数据卷）计量。清单不全或间隔超过 45 秒时单列未计量时长，按 UTC 月界和调价时刻切分区间。删除项目后账单转入管理员归档。此功能不扣款。

POST /api/v1/stacks 按模板逐项部署，每个栈限制 16 台，节点可选用创建实例时的配置参数。示例

```json
{"project":"default","name":"batch","nodes":[
  {"name":"worker","count":2,"image":"harbor.bin","network":"lan","flavor":"t1.small"}
]}
```

GET /api/v1/stacks 查看状态和成员。创建前持久化成员 ID，出错保留已建资源，标记 partial 方便核对。请先解除浮动 IP、卸载数据卷并停止成员，再调用 DELETE /api/v1/stacks/default/batch 永久删除对应成员及其系统盘。不会按名称收编其他实例。

### 异常状态处理

计算节点失联时，概览给缓存实例显示 unknown，原有实例的操作返回 503。主机元数据隔离期间暂停新增分配。自动调度要求同项目同网段的实例位于同一主机或同一交换网络。缩容按可服务数量检查下限，上一台仍在排空时不再摘除第二台，超过两分钟未关机则解除排空并进入冷却期。

新分配的固定租约记录待确认节点。创建未收到回执时，心跳会在清单完整后要求原节点持久化取消标记，仅在收到对应实例 ID 后释放孤立租约。旧节点不支持确认时保留地址。升级前已遗留且无目标节点的记录仍需人工核实。

### 异步任务与任期

向 POST /api/v1/instances、实例操作（串口除外）或 /api/v1/stacks 添加 Prefer: respond-async 和 Idempotency-Key 请求头，返回 202 和 Location。键长 1 至 40，允许字母、数字、连字符和下划线。相同令牌、路径、内容和键返回原任务，内容冲突返回 409。GET /api/v1/tasks 或 GET /api/v1/tasks/{id} 查询，DELETE 同一路径请求取消。已提交到宿主的请求不保证可撤销。任务只存摘要、时间、状态和资源标识，不保存令牌或初始化正文。

控制器切换后 queued 标为 interrupted，运行中的任务标为 inspect。核对节点清单后再决定是否用新键重试，不会自动重放不确定的操作。最多 512 项，普通终态保留至少 24 小时。长时间创建及实例操作期间仍可查询身份和任务，资源变更继续串行，避免重复预留。

多节点使用 -etcd 与 -fence 可在主机请求中传递首次成功选主事务的修订号。先升级所有 ReefVirt 节点并启用 -require-epoch，再开启此选项。旧节点不会执行任期检查。启动时确认节点均可访问，失联的旧节点仍须运维隔离。

### 联合身份和 HTTPS

控制器可同时传 -tls-cert 和 -tls-key 启用 HTTPS。可选 -federation /private/identity.json 使用 OAuth 2.0 令牌自省。仅显式的 Bearer oidc:ACCESS_TOKEN 发给已配置的 HTTPS 端点。本地管理令牌不会转发。客户端可用 X-Shoal-Project 选择授权项目。授权服务器负责登录、LDAP 联合、SSO 与 MFA，平台核对 active、iss、aud、exp、nbf 和授权映射。启用 requireMFA 时 amr 必须包含 mfa。密钥文件使用服务账号私有权限。

```json
{"endpoint":"https://id.example.org/introspect","issuer":"https://id.example.org","audience":"cloud","client":"shoal","secretFile":"/private/client-secret","requireMFA":true,"grants":{"user-123":{"research":"compute","audit":"viewer"}}}
```

配置变更后重启控制器。异步任务使用提交时解析的身份，执行前再次核对过期时间和项目。保留本地管理凭据供应急使用。

### 调度策略与镜像分发

可用 -placement /private/placement.json 配置项目 vCPU 总额和按文件名固定的 SHA-256，例如 {"vcpuLimits":{"default":16},"images":{}}。项目按所有已分配实例的核数累计。启动请求支持 zone、avoidInstance、requireKVM 和 imageSHA256，严格匹配节点能力并避开指定实例所在宿主。管理端 POST /api/v1/replicas/os.raw 提交 source、target 和 sha256，从已注册源端流式复制，已固定的镜像可省略摘要。目的节点必须支持在发布前校验内容，复制不会覆盖同名文件。使用有版本号的文件名，配对内核和 initrd 需分别分发。

使用支持 -local-dhcp 的节点时自动下发固定租约及网关和 DNS。使用 -lan-policy 的节点需要先配置受管子网。仅已声明能力的节点收取新字段，未开启这些特性的旧节点可继续使用默认创建流程。

### 卷交接与资源栈续跑

卸载卷后，向 /api/v1/volumes/{id}/{action} 发送 POST。grow 传 diskMiB，clone 与 snapshot 传新 name，move 传目标节点 target。快照计入项目磁盘额度，克隆后可以写入。move 需要同一共享池，配置中的节点名必须与状态目录末级一致。未收到最终确认时先检查两端归属，源端仍持有冻结卷时可用 cancel-move 与空对象解锁。

新建资源栈在成员缺失时报告 degraded。向 PUT /api/v1/stacks/{project}/{name} 提交相同模板可补建缺失成员或续跑失败的计划，也允许在末尾追加实例。已有成员按 ID 保留，不会因模板差异而替换数据。旧版缺少成员摘要的栈不支持该更新。缩容和回滚仍需显式核实数据并操作。

### 计量与告警集成

GET /api/v1/billing 返回费率变动历史 tariffs 和各月未计量秒数 unmeteredSeconds。管理员可查看注销项目的 archives，重新创建同名项目不会获得旧记录。用量基于快照估计，不能精确还原采样间隔内的短时使用，不应直接用于扣款。

管理员用 GET /api/v1/metrics 读取 Prometheus 文本格式的最新节点指标。聚合的客机 CPU 和网络数会随实例移出而减少。配置 -alert-webhook https://alerts.example.org/events 后会在告警触发和恢复时发送 JSON，SHOAL_ALERT_TOKEN 可指定接收端令牌。队列上限 128，每条最多三次投递，不跟随重定向，投递失败可从本地 alerts.ndjson 补采。

### 控制台运维

浏览器创建实例、执行在线迁移、实例快照和备份时会跳转至任务列表。已下发的操作取消后仍可能生效，遇到“需核对”请先查看节点资源再决定是否重试。子网页显示租约和待确认地址。管理员还可查看监控告警、审计日志并签发或撤销限时用户令牌。卸载卷后可从管理菜单扩容、克隆、创建快照和交接。资源栈的补建和追加需要重新提供原始节点模板。

### 计划维护

管理员顺序调用 POST /api/v1/hosts/{node}/drain 和 POST /api/v1/hosts/{node}/evacuate。前者暂停调度及启动，后者逐台迁移可移动的运行中 x86，并在每次迁移后从两端核对归属。目标必须符合资源预算、同可用区、同存储池和同交换网络等约束。源端使用端口过滤时目标也必须启用。带独立卷或公网绑定、已停止或不符合约束的实例保留原位，同步响应的 remaining 列出原因。异步任务显示迁出和剩余数量。若中途失败请先查明当前所有者，切勿直接关闭宿主。结束维护后调用 POST /api/v1/hosts/{node}/activate。

该流程仅用于源节点仍响应时的计划维护。突发失联时，需先在基础设施层隔离原节点写入，并从备份或已核实归属的数据恢复。

### 控制器迁移与恢复

先停写并释放主锁。用 shoalstack -state /srv/shoal -registry-export /secure/copy 导出，随后用 shoalstack -state /srv/fresh -registry-import /secure/copy 导入。两边都可以独立加上 -etcd 和 -cluster。导出文件和目标注册表必须不存在。文件包含项目令牌哈希和计费记录，需加密保管，另存 admin.token、证书、外部配置、节点数据、镜像与审计日志。校验和用于发现损坏，导入仅使用可信备份。回滚时恢复到空目录或新命名空间并完成节点对账后再放行。

-etcd 支持同一个集群的多个网关，以逗号分隔。连接建立失败会换入口，结果不明的写操作不自动重发。超过 384 KiB 的注册表按 384 KiB 分块，交替写入两组键，最后在主租约保护下切换带 SHA-256 的清单，总上限 32 MiB。旧版本不能读取该清单。升级前请导出并统一控制器版本，按 etcd 规范配置压缩与快照。仍按整份状态保存，需监测写入放大。

### 独立入口

用 shoalstack -edge /etc/shoal/edge.json 在单独进程运行静态转发，无需控制器令牌、状态目录或计算节点权限。可将同一组服务部署在两台入口机，并由外部负载均衡器或主备路由负责对外地址。避免与 -services 重复监听。独立入口不执行自动伸缩。

```json
[{"name":"web","project":"default","listen":"127.0.0.1:8443","protocol":"http","min":1,"target":10,"healthPath":"/ready","certificate":"/etc/shoal/web.pem","key":"/etc/shoal/web.key","members":[{"id":"vm-a","address":"10.10.0.5:8080"}]}]
```

可省略证书和私钥以使用明文 HTTP。后端为受信网络的 HTTP，生产中需另行保护后端链路。HTTP 探测仅接受 2xx，不跟随重定向。无 healthPath 或 TCP 模式只探测连接。每五秒探测，停止进程时先停止接收新连接，现有连接最多排空三十秒。入口地址漂移、长连接重连和证书轮换由部署方负责。

### 镜像范围与引用

在 -placement JSON 中使用 visibility 将文件名映射到获准使用它的项目数组，未列出的镜像仍公开给所有项目，空数组禁止用于新建。例如 {"visibility":{"private.raw":["ops"]}}。可再指定 catalogSHA256 为 ReefVirt 签名清单原始字节的摘要，只有报告匹配清单的节点可接收新实例和迁入。请先部署 ReefVirt 的 -catalog 和 -catalog-key，使用独立文件名保留旧版本。

GET /api/v1/images 按权限返回模板摘要、报告可用的节点及引用该模板的实例。若 complete 为 false，请勿据此清理模板。节点报告文件存在，真正的内容校验在导入、建机及再次读取介质时执行。清单和授权文件由运维维护，更新时需滚动重载。

### 发布演练

在隔离测试机并排检出三个仓库，兼容版本以 .github/workflows/check.yml 中的提交为准。make recovery 会启动临时 ReefVirt 和 Harbor，向数据卷写入计数，冷备节点与控制器，恢复到新的空目录，再从客户机读回计数。GitHub CI 运行此演练。make quorum 需要 etcd 可执行程序，在本机创建三个成员并停止当选主节点，验证剩余成员可续租及读写。

在附有 Linux 测试镜像的 Linux amd64 主机上运行以下命令，另需 Git、Go、Node、C++20、OpenSSL 和 etcd。

```sh
TEST_QEMU=/usr/bin/qemu-system-x86_64 X86_IMAGES=/srv/fixtures scripts/release-check.sh
```

测试目录须提供 debian.x86 内核和 debian.initrd。测试客机需在串口启动 Linux shell、加载 VirtIO 块与网络驱动，打印 GUEST-READY x86_64 CPUs=N（N 为实际核数），将用户网络地址设为 10.0.2.15/24，并支持 ip、nc 和常规 BusyBox 命令。脚本生成一次性测试证书，运行竞态检查、迁移、卷热挂载、备份、网关更换、冷恢复、主节点故障和跨仓联调。关键用例跳过会使脚本失败。输出的基准仅测量 50 台逻辑节点下过滤和编码租户清单的 CPU 与内存开销，不含网络与宿主等待。

正式发布前，先备份注册表、镜像签名清单、密钥及停写的节点数据，在隔离环境执行恢复并以真实工作负载校验。先升级计算代理与 MinnowVM，在同版本节点之间迁移，再更新控制器。替换网关可以保留客机，替换运行时仍须迁出或关机。回滚时使用匹配版本的状态和二进制文件，确认上个控制器和原节点已停止写入，并核对卷归属、租约和网络策略后再接流量。跨物理机、KVM、设备直通、特权网络、真实共享存储、服务中断上限与长期容量需要在部署环境另行验证。

### 加密冷备

scripts/cold-backup.sh 使用已有的专用 restic 仓库。先暂停写入，完成应用一致性检查，停止所有控制器和运行时，并阻止编排器自动重启。各节点状态目录需在备份机可访问且末级名称唯一。TMPDIR 应设在受保护的加密临时盘上，需能容纳完整的明文副本。独立保管仓库密码，限制备份仓库写入权限，定期演练恢复。

```sh
export RESTIC_REPOSITORY=/mnt/backup/private-cloud
export RESTIC_PASSWORD_FILE=/run/secrets/restic
export SHOAL_CLUSTER=west
scripts/cold-backup.sh save /srv/control /srv/compute/node1 /srv/compute/node2
scripts/cold-backup.sh check
scripts/cold-backup.sh retention-plan
scripts/cold-backup.sh restore "$SNAPSHOT_ID" /srv/isolated-restore
```

可将 RESTIC_REPOSITORY 指向受信远端。使用 etcd 时设置 SHOAL_ETCD 指向原集群网关，SHOAL_CLUSTER 应等于命名空间。save 的 JSON 输出给出 snapshot_id。保存注册表、admin.token 和节点归档，不含外置镜像、固件、独立证书、外部网络及运维配置。retention-plan 预览每日 7 份、每周 5 份、每月 12 份的策略，不执行删除。恢复只发布到新目录，先恢复为本地注册表，不连接线上 etcd，不自动启动任何实例。运行 make encrypted-recovery 可在一次性本地仓库演练。请在上线前检查远端恢复时间和应用交易记录。

### 核对创建回执

异步建机提交时分配稳定的实例 ID 并返回 resource。在首次节点调用前写入目标 node、项目和阶段 stage。控制器重启或回执丢失后，管理员可在任务页点击“核对”，或 POST /api/v1/tasks/{task}/reconcile。仅处理具有原始节点记录的 inspect 建机任务。全量清单中唯一匹配且运行的实例可确认完成。失联、重复 ID、位置不符或未启动时先调查。实例缺失时，只有原节点持久化拒绝延迟创建的记录并确认后才会释放地址。该操作不会重新创建客机。控制器串行执行资源变更，慢写入期间仍采集监控数据。
