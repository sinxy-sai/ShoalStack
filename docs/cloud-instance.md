# 用 Debian 云镜像验收三层系统

适用环境是可信的 Linux 试验机，已安装 Go、Node、GNU Make、C++20 工具链、qemu-system-x86_64、qemu-img、genisoimage 和 curl。准备经过发布方校验的独立 Debian 12 genericcloud amd64 QCOW2 文件及自己的 SSH 公钥。示例在一台机器上使用本地回环，不需要开放公网管理端口。

从 ShoalStack 目录编译并建立私有实验目录。三个仓库必须在同一级目录。下面的命令在 Bash 中执行。

```bash
make stack
umask 077
root=$(mktemp -d)
mkdir -m 700 "$root/images" "$root/fabric"
../ReefVirt/bin/reefvirtd -state "$root/node" -images "$root/images" \
  -vm "$PWD/../MinnowVM/build/minnowvm" -qemu qemu-system-x86_64 \
  -memory 2048 -storage 12000 -fabric "$root/fabric" &
reef_pid=$!
bin/shoalstack -host "node=$root/node/reef.sock" -state "$root/control" \
  -listen 127.0.0.1:3000 -floating-ips 127.0.0.2 -dhcp-fabric "$root/fabric" &
shoal_pid=$!
```

1. 用 `$root/control/admin.token` 在本机控制台登录。创建项目 team，给它 2 台、2048 MiB 内存及 10000 MiB 存储的配额，再切换到该项目。
2. 在镜像页添加 cloud 规格，选择 1 vCPU、1024 MiB 内存、4096 MiB 磁盘。上传 .qcow2 文件，等待导入完成。
3. 如需私有地址，在创建实例前用管理员 API 注册子网。此步不配置公共网络路由。

```bash
curl --fail --config - -H 'Content-Type: application/json' \
  -d '{"project":"team","vpc":"test","name":"lan","cidr":"192.168.82.0/24"}' \
  http://127.0.0.1:3000/api/v1/subnets <<CONFIG
header = "Authorization: Bearer $(cat "$root/control/admin.token")"
CONFIG
```

4. 创建实例 realvm，使用刚导入的镜像、cloud.x86 及网络 lan。展开初始化设置，粘贴单行 SSH 公钥。可选用户数据如下。

```yaml
#cloud-config
runcmd:
  - echo persisted > /root/testfile
```

5. 创建安全组，填写 `tcp 32153 22`。分配 127.0.0.2 并将该安全组与实例绑定。在可信控制台检查 SSH 主机指纹后连接。

```bash
ssh -p 32153 debian@127.0.0.2
sudo cloud-init status --wait
ip -brief -4 addr
sudo cat /root/testfile
```

6. 退出 SSH，在控制台请求正常关机，待状态变为已关机后重启并再次读取文件。软件模拟的首次启动可能需要数分钟。若 SSH 尚未就绪，请从串口观察 Cloud-init 进度。
7. 实验结束先关机，然后执行 `kill -TERM "$shoal_pid" "$reef_pid"`。保留实验目录直到确认无需系统盘、令牌与日志。私密数据不要提交到 Git。
