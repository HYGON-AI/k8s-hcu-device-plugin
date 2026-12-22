<!--
SPDX-License-Identifier: Apache-2.0
Copyright 2026 Hygon Information Technology Co., Ltd.
-->

# Hygon HCU Device Plugin

Hygon HCU Device Plugin 是一个 Kubernetes 设备插件（Device Plugin），以 DaemonSet 方式部署到每个 HCU 节点，实现 [Kubernetes Device Plugin API](https://kubernetes.io/docs/concepts/extend-kubernetes/compute-storage-net/device-plugins/)，将节点上的海光 HCU 资源注册到集群，供 Pod 申请使用。

当前版本：**v3.0.3**

## 目录

- [功能特性](#功能特性)
- [使用模式对比](#使用模式对比)
- [架构概览](#架构概览)
- [代码结构](#代码结构)
- [前置要求](#前置要求)
- [资源注册策略](#资源注册策略)
- [配置参数](#配置参数)
- [部署](#部署)
- [使用示例](#使用示例)
- [构建](#构建)
- [验证](#验证)
- [License](#license)
- [第三方声明](#第三方声明)

## 功能特性

- **物理 HCU**：发现、注册、健康检查与整卡分配
- **预切分 vHCU**：支持管理员预先划分的虚拟 HCU 实例的注册、健康检查与调度
- **动态切分 vHCU（HAMi 模式）**：Pod 启动时按算力/显存需求动态创建 vHCU，Pod 退出后自动回收；支持在 `initContainers` 与业务容器中申请 vHCU
- **预切分 MIG HCU**：支持 MIG 实例的注册、健康检查与调度
- **资源名前缀可配置**：通过 `RESOURCE_PREFIX`（`hcu` / `*cu`）兼容旧版 *CU 集群的资源名、HAMi 注解与设备 UUID
- **NUMA 拓扑感知**：向 Kubelet 上报设备的 NUMA 节点信息
- **拓扑信息注册**（HAMi 模式）：将节点 HCU 互联拓扑写入 `kube-system/hcu-topology-info` ConfigMap

## 使用模式对比

| 模式 | 注册策略 | 典型资源 | 是否需要预切分 | 是否需要 Scheduler |
|------|----------|----------|----------------|-------------------|
| 物理整卡 | `hcu` / `mixed` | `hygon.com/hcu` | 否 | 否 |
| 预切分 vHCU | `vhcu` / `mixed` | `hygon.com/hcu-share-4c-16g` | 是（`hy-smi virtual`） | 否 |
| 动态切分 vHCU | `hami` | `hygon.com/hcunum` + `hcucores` + `hcumem` | 否 | 是（[HAMi调度器](https://project-hami.io/zh/docs/core-concepts/scheduling)、[k8s-hcu-scheduler](https://developer.sourcefind.cn/document/6e17c8bc-cc32-11f1-9b14-0242ac150003?id=bbbab6ed-df5f-11f1-bddc-0242ac150003&title=2+Kubernetes%E9%9B%86%E7%BE%A4HCU%E8%99%9A%E6%8B%9F%E5%8C%96&version=66590f1e-df5f-11f1-bddc-0242ac150003)） |
| MIG | `mig` | `hygon.com/hcu-mig-*` | 是（`hy-smi mig`） | 否 |

## 架构概览

### 物理 / 预切分模式

```
┌─────────────────────────────────────────────────────────┐
│                    Kubernetes Node                       │
│  ┌──────────────┐    ┌──────────────────────────────┐   │
│  │   Kubelet    │◄──►│  HCU Device Plugin (DaemonSet)│   │
│  └──────────────┘    │  - ListAndWatch 设备列表      │   │
│                      │  - Allocate 分配设备到容器      │   │
│                      │  - 健康检查 (DCGM)             │   │
│                      └──────────┬───────────────────┘   │
│                                 │ DCGM                   │
│                      ┌──────────▼───────────────────┐   │
│                      │  /dev/dri  /dev/kfd  /dev/mkfd│   │
│                      │  /etc/vdev  /etc/dmi_mig_config│  │
│                      └──────────────────────────────┘   │
└─────────────────────────────────────────────────────────┘
```

### 动态切分 vHCU（HAMi 模式）

```
  Pod (hcunum/hcucores/hcumem)
           │
           ▼
  ┌─────────────────────┐
  │  Admission Webhook   │  改写 schedulerName，写入算力/显存注解
  └─────────┬───────────┘
            ▼
  ┌─────────────────────┐
  │  HCU Scheduler       │  选择节点与物理卡，写入分配注解
  └─────────┬───────────┘
            ▼
  ┌─────────────────────┐
  │  HCU Device Plugin   │  Allocate 阶段动态创建 vHCU，挂载配置文件
  │  (strategy=hami)     │  Pod 退出后自动销毁 vHCU
  └─────────────────────┘
```

## 代码结构

```
k8s-hcu-device-plugin/
├── cmd/
│   └── main.go                          # 程序入口：CLI 参数解析、DCGM 初始化、按策略启动插件
├── internal/pkg/
│   ├── plugin/
│   │   ├── plugin.go                    # Device Plugin 核心：ListAndWatch / Allocate / 健康检查
│   │   └── register.go                  # HAMi 模式：节点注解注册、Pod Informer、拓扑 ConfigMap
│   ├── util/
│   │   ├── hcu.go                       # HCU 设备发现、资源命名、NUMA / 健康检查
│   │   ├── util.go                      # HAMi 调度注解编解码、Pod / Node 补丁
│   │   ├── types.go                     # 设备与容器数据结构、常量定义
│   │   └── client/
│   │       └── client.go                # Kubernetes InCluster / kubeconfig 客户端
│   ├── log/
│   │   └── log.go                       # 全工程唯一日志入口（klog v2 封装、等级门控）
│   └── api/
│       └── device_register.go           # 设备信息 API 数据结构
├── deployment/
│   ├── static/                          # kubectl 直部署清单
│   │   ├── k8s-hcu-plugin.yaml          # mixed 模式（物理 HCU + 预切分 vHCU）
│   │   ├── k8s-hcu-plugin-mig.yaml      # MIG 模式
│   │   └── k8s-hcu-plugin-hami.yaml     # HAMi 动态切分模式（含 RBAC）
│   └── helm/                            # Helm Chart
│       ├── k8s-hcu-plugin/              # mixed 模式
│       ├── k8s-hcu-plugin-mig/          # MIG 模式
│       └── k8s-hcu-plugin-hami/         # HAMi 模式
├── demo/                                # Pod 使用示例
│   ├── pytorch-hcu.yaml                 # 物理 HCU
│   ├── pytorch-hcu-share.yaml           # 预切分 vHCU
│   ├── pytorch-hcu-mig.yaml             # MIG HCU
│   └── pytorch-hcu-dynamic-vhcu.yaml    # 动态切分 vHCU
├── build.sh                             # 编译二进制、构建镜像、导出离线包
├── Dockerfile                           # 运行时镜像（依赖节点挂载的 /opt/hyhal）
├── go.mod / go.sum                      # Go 模块依赖
├── LICENSE
├── THIRD_PARTY_NOTICES.md               # 第三方开源组件声明（版本 / 许可证 / 版权 / 修改情况）
└── README.md
```

### 核心模块说明

| 模块 | 职责                                                                                             |
|------|------------------------------------------------------------------------------------------------|
| `cmd/main.go` | 解析 `--strategy` 等 CLI 参数，初始化 DCGM，按策略为每种资源类型启动独立的 Device Plugin 实例                             |
| `plugin/plugin.go` | 实现 Kubelet Device Plugin gRPC 接口：`ListAndWatch` 上报设备列表，`Allocate` 将设备挂载到容器                     |
| `plugin/register.go` | HAMi 模式下监听 Pod 事件、向节点写入设备注册注解、维护 `hcu-topology-info` ConfigMap                                 |
| `util/hcu.go` | 通过 [hcu-dcgm](https://github.com/HYGON-AI/hcu-dcgm) 发现物理卡 / vHCU / MIG 实例，生成 `hygon.com/*` 资源名 |
| `util/util.go` | 与 [k8s-hcu-scheduler](https://developer.sourcefind.cn/document/6e17c8bc-cc32-11f1-9b14-0242ac150003?id=bbbab6ed-df5f-11f1-bddc-0242ac150003&title=2+Kubernetes%E9%9B%86%E7%BE%A4HCU%E8%99%9A%E6%8B%9F%E5%8C%96&version=66590f1e-df5f-11f1-bddc-0242ac150003) 协作的注解编解码、节点锁、Pod 分配状态管理                            |
| `util/client` | 集群内 Kubernetes API 访问（InCluster 优先，回退 kubeconfig）                                              |
| `log/log.go` | 全工程统一日志入口：封装 klog v2，实现 `--log-severity` 等级门控与 glog（dpm 依赖）参数桥接                                |

### 运行时依赖

| 依赖                                                                                  | 说明 |
|-------------------------------------------------------------------------------------|------|
| [hcu-dcgm](https://github.com/HYGON-AI/hcu-dcgm)                                    | Go 模块，提供 HCU 设备发现、vHCU 创建/销毁、健康检查等能力 |
| [Project-HAMi/HAMi](https://github.com/Project-HAMi/HAMi)                           | HAMi 模式下的节点锁与调度协作工具 |
| [kubevirt/device-plugin-manager](https://github.com/kubevirt/device-plugin-manager) | Device Plugin 生命周期管理框架 |
| 节点 `/opt/hyhal`                                                                     | 运行时通过 hostPath 挂载，提供 HCU 底层库（镜像内不打包） |

## 前置要求

### 集群与节点

| 项目 | 说明 |
|------|------|
| Kubernetes 集群 | 已安装 HCU 的 Worker 节点 |
| HCU 驱动 | 节点已正确安装 HCU 驱动，`/sys/class/kfd` 存在 |
| hyhal | 节点存在 `/opt/hyhal` 目录，部署时以 hostPath 挂载到插件容器 |
| vHCU 功能 | 驱动版本 ≥ 6.2.26（6.2.26 之后虚拟化命令为 `hy-smi virtual`） |
| 节点标签 | 建议部署 [k8s-hcu-label-node](https://developer.sourcefind.cn/document/bcbc8670-cc34-11f1-9b14-0242ac150003?id=942b80d3-df5e-11f1-bddc-0242ac150003&title=1+HCU-Lable-Node&version=942b0973-df5e-11f1-bddc-0242ac150003) 自动为 HCU 节点打上 `hygon.com/hcu=true` 等标签 |
| 动态 vHCU 额外要求 | DTK ≥ 24.04、`hy-smi` ≥ v1.6.0，并部署 [k8s-hcu-scheduler](https://developer.sourcefind.cn/document/6e17c8bc-cc32-11f1-9b14-0242ac150003?id=bbbab6ed-df5f-11f1-bddc-0242ac150003&title=2+Kubernetes%E9%9B%86%E7%BE%A4HCU%E8%99%9A%E6%8B%9F%E5%8C%96&version=66590f1e-df5f-11f1-bddc-0242ac150003) |

### 本地构建

| 项目 | 说明 |
|------|------|
| Go | ≥ 1.22（见 `go.mod`） |
| CGO | 必须启用（`CGO_ENABLED=1`），用于链接 DCGM 库 |
| Docker | 构建容器镜像时需要 |
| HCU 节点 | 编译可在普通机器完成；功能验证需在已安装驱动的 HCU 节点上进行 |

## 资源注册策略

通过 `--strategy` 参数或环境变量 `RESOURCE_REGISTER_STRATEGY` 控制插件注册的资源类型：

| 策略 | 说明 | 注册的资源示例 |
|------|------|----------------|
| `hcu` | 仅注册物理 HCU | `hygon.com/hcu` |
| `vhcu` | 仅注册预切分 vHCU | `hygon.com/hcu-share-4c-16g` |
| `mig` | 仅注册 MIG 实例 | `hygon.com/hcu-mig-4g-31gb` |
| `mixed`（默认） | 同时注册物理 HCU 与 vHCU | `hygon.com/hcu`、`hygon.com/hcu-share-*` |
| `hami` | 动态共享模式 | `hygon.com/hcunum`（可选 `hcucores`、`hcumem`） |

### 资源命名规则（POLICY=0，默认）

- **物理 HCU**：`hygon.com/hcu`
- **预切分 vHCU**：`hygon.com/hcu-share-{CU数}c-{显存GB}g`，例如 `hygon.com/hcu-share-4c-16g`
- **MIG**：`hygon.com/hcu-mig-{规格}`，例如 `hygon.com/hcu-mig-4g-31gb`
- **动态 vHCU**：`hygon.com/hcunum`、`hygon.com/hcucores`、`hygon.com/hcumem`

`POLICY` 参数还支持按设备型号命名（`1`）或按型号+显存+CU 命名（`2`），详见下方配置参数说明。

## 配置参数

| 参数 / 环境变量 | 默认值 | 说明                                                                                        |
|----------------|--------|---------------------------------------------------------------------------------------------|
| `--strategy` / `RESOURCE_REGISTER_STRATEGY` | `mixed` | 资源注册策略                                                                                |
| `--policy` / `POLICY` | `0` | 资源命名策略：`0` 默认命名；`1` 使用设备型号；`2` 型号+显存+CU                              |
| `--resource-prefix` / `RESOURCE_PREFIX` | `hcu` | 产品族前缀：`hcu`（默认）或 `*cu`（兼容旧版 *CU 集群资源名 / 注解 / UUID）                  |
| `--pulse` / `PULSE` | `30` | 设备健康检查间隔（秒）                                                                      |
| `--node-name` / `NODE_NAME` | - | 当前节点名称（部署时通过 Downward API 注入）                                                |
| `--topology-register` / `TOPOLOGY_REGISTER` | `true` | HAMi 模式下是否注册 HCU 拓扑到 ConfigMap                                                    |
| `--resource-multiple` / `RESOURCE_MULTIPLE` | `false` | HAMi 模式下是否额外向 Kubelet 注册 `hcucores` 和 `hcumem` 资源                              |
| `--device-split-count` / `DEVICE_SPLIT_COUNT` | `4` | HAMi 模式下单张物理 HCU 最多可切分的 vHCU 数量（须大于 0）                                  |
| `--log-level` / `LOG_LEVEL` | `2` | 详细日志级别（0-10），控制 `V(n)` 日志的输出粒度                                            |
| `--log-severity` / `LOG_SEVERITY` | `INFO` | 日志输出的最低等级：`INFO` / `WARNING` / `ERROR`。设为 `WARNING` 时丢弃 Info 与 `V(n)` 日志 |

> 日志统一使用 klog，全部输出到 stderr（不落盘），由容器运行时统一收集。

### RESOURCE_PREFIX 与旧版 *CU 兼容

| `RESOURCE_PREFIX` | 扩展资源示例                                      | HAMi 设备注解           | 设备 UUID      |
|-------------------|---------------------------------------------------|-------------------------|----------------|
| `hcu`（默认）     | `hygon.com/hcu`、`hcunum` / `hcucores` / `hcumem` | `hami.io/hcu-devices-*` | `HCU-<serial>-<uniqueid>` |
| `*cu`             | `hygon.com/*cu`、`*cunum` / `*cucores` / `*cumem` | `hami.io/*cu-devices-*` | `*CU-<serial>-<uniqueid>` |

设备 UUID 由 DCGM 上报的序列号（`DeviceId`）与硬件唯一 ID（`UniqueId`，形如 `0x0000000012345678`）拼接而成，避免序列号重复或丢失时设备互相覆盖。若驱动或固件不支持硬件唯一 ID（读取失败或返回 0），则退回到仅用序列号的 `HCU-<serial>` 形式。

旧版 *CU 集群升级时，将 Device Plugin（及配套调度器）的 `RESOURCE_PREFIX` 设为 `*cu` 即可保持原有 YAML 中的资源名与 UUID 前缀不变。节点标签（如 `hcu=on` / `hygon.com/hcu=true`）与资源名前缀解耦，DaemonSet 亲和性仍按原集群标签配置。

**注意**：plugin 与 scheduler 必须使用相同前缀；同一集群滚动升级时不要混用 `hcu` / `*cu`。

### 节点标签前缀（LABEL_PREFIX）必须与 nodeAffinity 和 nodeSelector 一致

本组件的 DaemonSet 通过 `nodeAffinity`（mixed 模式）或 `nodeSelector`（MIG 模式）匹配节点标签来定位 HCU 节点，默认键为 `hygon.com/hcu`，值 `"true"`。以 `nodeAffinity` 为例：

```yaml
affinity:
  nodeAffinity:
    requiredDuringSchedulingIgnoredDuringExecution:
      nodeSelectorTerms:
      - matchExpressions:
        - key: hygon.com/hcu      # ← 必须与 k8s-hcu-label-node 的 LABEL_PREFIX 一致
          operator: In
          values:
          - "true"
```

`k8s-hcu-label-node` 会用环境变量 `LABEL_PREFIX` 决定写入哪个键（默认 `hygon.com/hcu`，附加标签为 `<前缀>.name` / `<前缀>.cu-count` / `<前缀>.vram` / `<前缀>.driver-version`）。**两者不一致时，节点上不会出现被匹配的标签，DaemonSet 的期望副本数会变成 0，Pod 一个都不会创建**，也不会报错，只表现为静默不生效。

> 注意区分两套前缀：`RESOURCE_PREFIX` 只影响扩展资源名（`hygon.com/hcu` 资源、`hcunum` 等），与节点标签无关；节点标签只由 `LABEL_PREFIX` 决定。

**修改了 `LABEL_PREFIX` 时的同步步骤**

1. 确认 label-node 实际使用的前缀：

   ```bash
   kubectl -n kube-system get ds hcu-label-node -o jsonpath='{.spec.template.spec.containers[0].env[?(@.name=="LABEL_PREFIX")].value}'
   ```

2. 把本组件中所有匹配该标签的位置改成相同前缀：

   | 部署方式 | 需要修改的文件 |
   |---------|---------------|
   | 静态清单（mixed） | `deployment/static/k8s-hcu-plugin.yaml` 中 `nodeAffinity` 的 `key` |
   | 静态清单（MIG） | `deployment/static/k8s-hcu-plugin-mig.yaml` 中 `nodeSelector` 的键 |
   | 静态清单（HAMi） | **无需修改**：使用手动标签 `hcu: "on"`，不受 `LABEL_PREFIX` 影响 |
   | Helm（mixed） | `deployment/helm/k8s-hcu-plugin/templates/daemonset.yaml`（`nodeAffinity` 为硬编码，需直接改模板） |
   | Helm（MIG） | MIG chart 的 `values.yaml` 中 `nodeSelector` 里的 `hygon.com/hcu`（`hcu-mode: mig` 保持不变） |
   | Helm（HAMi） | **无需修改**：`nodeSelector` 为 `hcu: "on"` |

   同一集群里混合使用 mixed / MIG 清单时，这两处都要改，否则只有一种模式的 Pod 起不来。HAMi 模式的节点需手动打 `hcu=on`（`kubectl label node <node> hcu=on`），label-node 不会写该标签；这类节点上 label-node 仍会打 `hygon.com/hcu=true`，两个标签并存是正常的。

3. 重新 apply 后验证：

   ```bash
   kubectl -n kube-system get ds hcu-dp-ds hcu-dp-ds-mig hcu-dp-ds-hami
   # DESIRED 应为 HCU 节点数；若为 0，说明标签键仍未对上
   kubectl get node <node> --show-labels | tr ',' '\n' | grep hygon
   ```

**排查：DaemonSet 已创建但 `DESIRED: 0`**

按顺序检查：

- 节点上是否存在标签，且键名与 `nodeAffinity` / `nodeSelector` 完全一致（含大小写、点号位置，如 `hygon.com/hcu` 不能写成 `hygon.com/hcu=true`）；
- label-node Pod 是否正常，`kubectl -n kube-system logs <label-node-pod>` 中会打印 `Label prefix: <前缀>`；
- 节点是否被 `hcu-mode: mig` / `hcu: on` 排除条件过滤掉（mixed 清单会排除这两类节点，需改用对应的 MIG / HAMi 清单）。

## 部署

部署清单位于 `deployment/static/`（kubectl 直部署）和 `deployment/helm/`（Helm Chart）。

### 1. 安装 HCU 驱动

在 HCU 节点上安装并加载 HCU 驱动，确认 `hy-smi` 或 `hy-smi virtual` 可正常识别设备。

### 2. 部署节点标签组件（推荐）

```bash
# 部署 k8s-hcu-label-node，自动为 HCU 节点打标签 hygon.com/hcu=true
kubectl apply -f k8s-hcu-label-node.yaml
```

如果 label-node 使用了非默认的 `LABEL_PREFIX`，本组件的 `nodeAffinity` / `nodeSelector` 必须同步为相同前缀，否则 DaemonSet 不会创建任何 Pod。详见上文 [节点标签前缀（LABEL_PREFIX）必须与 nodeAffinity 和 nodeSelector 一致](#节点标签前缀label_prefix必须与-nodeaffinity-和-nodeselector-一致)。

### 3. 物理 HCU + 预切分 vHCU（mixed 模式，默认）

适用于普通 HCU 节点及已预切分 vHCU 的共享节点。DaemonSet 通过节点亲和性调度到 `hygon.com/hcu=true` 且非 MIG/HAMi 专用节点。

```bash
kubectl apply -f deployment/static/k8s-hcu-plugin.yaml
```

**预切分 vHCU 步骤**（在需要共享 HCU 的节点上执行）：

1. 在物理 HCU 上创建 vHCU 实例：

```bash
# 6.2.26 之前
hy-virtual -d ${dev_id} \
  -create-vdevices ${num_vhcu} \
  -vdevice-compute-units $<cu_num, ...> \
  -vdevice-memory-size $<mem_size, ...>

# 6.2.26 及之后
hy-smi virtual -h   # 查看具体用法
```

2. 为节点打标签（可选，用于标识共享模式节点）：

```bash
kubectl label nodes <node-name> hcu-mode=share
```

3. 部署 Device Plugin（mixed 模式会自动发现并注册 vHCU 资源）。

### 4. MIG HCU 模式

1. 在物理 HCU 上创建 MIG 实例：

```bash
hy-smi mig -cgi ${gi_profile_id} -C -i ${dev_id}
# 更多用法：hy-smi mig -h 或参考《Hygon HCU Multi-Instance 使用手册》
```

2. 为节点打标签：

```bash
kubectl label nodes <node-name> hcu-mode=mig
```

3. 部署 MIG Device Plugin：

```bash
kubectl apply -f deployment/static/k8s-hcu-plugin-mig.yaml
```

### 5. 动态切分 vHCU（HAMi 模式）

动态切分模式下，Device Plugin 在 Pod 容器启动的 `Allocate` 阶段调用 DCGM 动态创建 vHCU，Pod 结束后自动销毁，无需管理员提前划分实例。

**部署步骤：**

1. 为节点打标签：

```bash
kubectl label nodes <node-name> hcu=on
```

2. 部署 HAMi Device Plugin（含 RBAC）：

```bash
kubectl apply -f deployment/static/k8s-hcu-plugin-hami.yaml
```

3. 部署 HCU Scheduler 扩展组件（准入 Webhook + 自定义调度器），详见 [k8s-hcu-scheduler 部署文档](https://developer.sourcefind.cn/document/6e17c8bc-cc32-11f1-9b14-0242ac150003?id=bbbab6ed-df5f-11f1-bddc-0242ac150003&title=2+Kubernetes%E9%9B%86%E7%BE%A4HCU%E8%99%9A%E6%8B%9F%E5%8C%96&version=66590f1e-df5f-11f1-bddc-0242ac150003)，安装包下载地址：[k8s-hcu-scheduler](https://download.sourcefind.cn:65024/5/main/Kubernetes%E6%8F%92%E4%BB%B6/dcu-scheduler)：

```bash
kubectl apply -f cert-manager.yaml
# 安装 cert-manager 后
kubectl apply -f vhcu-admission-webhook.yaml
kubectl apply -f vhcu-scheduler.yaml
```

4. 确认节点已上报资源：

```bash
kubectl describe node <node-name> | grep -E 'hcunum|hcu-register'
```

### Helm 部署

```bash
# 默认 mixed 模式
helm install hcu-dp deployment/helm/k8s-hcu-plugin/

# MIG 模式
helm install hcu-dp-mig deployment/helm/k8s-hcu-plugin-mig/

# HAMi 模式
helm install hcu-dp-hami deployment/helm/k8s-hcu-plugin-hami/
```

> **注意**：Helm Chart 与 static 清单当前均使用镜像 tag `v3.0.3`。若构建了其他版本，需同步修改 `values.yaml` 中的 `image.tag`。

## 使用示例

`demo/` 目录提供了各类 HCU 资源的 Pod 示例，可直接 `kubectl apply -f demo/<文件名>` 使用。

### 物理 HCU（整卡）

```yaml
apiVersion: v1
kind: Pod
metadata:
  name: hcu-pytorch-demo
spec:
  containers:
    - name: hcu-pytorch-demo
      image: harbor.sourcefind.cn:5443/hcu/admin/base/pytorch:2.1.0-ubuntu22.04-dtk24.04.2-py3.10
      command: [ "/bin/bash", "-c", "--" ]
      args: [ "sleep infinity & wait" ]
      resources:
        limits:
          hygon.com/hcu: 1
```

```bash
kubectl apply -f demo/pytorch-hcu.yaml
```

### 预切分 vHCU

管理员需提前在节点上用 `hy-smi virtual` 划分实例，Device Plugin 以 `mixed` 或 `vhcu` 策略注册后，Pod 按规格名称申请：

```yaml
apiVersion: v1
kind: Pod
metadata:
  name: hcu-share-pytorch-demo
spec:
  containers:
    - name: hcu-share-pytorch-demo
      image: harbor.sourcefind.cn:5443/hcu/admin/base/pytorch:2.1.0-ubuntu22.04-dtk24.04.2-py3.10
      securityContext:
        privileged: true
      command: [ "/bin/bash", "-c", "--" ]
      args: [ "sleep infinity & wait" ]
      resources:
        limits:
          hygon.com/hcu-share-4c-16g: 1   # 按节点实际上报的规格名称替换
```

> 每个容器当前仅支持申请 1 个预切分 vHCU 实例。

```bash
kubectl apply -f demo/pytorch-hcu-share.yaml
```

### MIG HCU

```yaml
apiVersion: v1
kind: Pod
metadata:
  name: hcu-mig-pytorch-demo
spec:
  containers:
    - name: hcu-mig-pytorch-demo
      image: harbor.sourcefind.cn:5443/hcu/admin/base/pytorch:2.1.0-ubuntu22.04-dtk24.04.2-py3.10
      command: [ "/bin/bash", "-c", "--" ]
      args: [ "sleep infinity & wait" ]
      resources:
        limits:
          hygon.com/hcu-mig-4g-31gb: 1   # 按实际 MIG Profile 替换
```

```bash
kubectl apply -f demo/pytorch-hcu-mig.yaml
```

### 动态切分 vHCU（HAMi 模式）

Pod 通过三个扩展资源声明 HCU 需求，由 Scheduler 选择物理卡，Device Plugin 在容器启动时动态创建 vHCU：

| 资源（`RESOURCE_PREFIX=hcu`） | 含义 | 取值说明 |
|------|------|----------|
| `hygon.com/hcunum` | HCU 槽位数 | 通常为 `1`；当算力或显存非零时，只能为 `1` |
| `hygon.com/hcucores` | 算力占比 | 1–100，`100` 表示独占整卡算力 |
| `hygon.com/hcumem` | 显存申请量 | 单位为 **MiB**（默认 `RESOURCE_MULTIPLE=false`） |

> 若 `RESOURCE_PREFIX=*cu`，上表资源名对应为 `hygon.com/*cunum`、`*cucores`、`*cumem`。

> **资源组合说明：** 仅申请 `hygon.com/hcunum` 为独占整卡；`hygon.com/hcunum` + `hygon.com/hcumem` 为仅申请显存、共享物理卡算力的 vHCU；三者同时申请则按指定算力与显存拆分 vHCU。若申请了 `hygon.com/hcucores` 但缺省 `hygon.com/hcumem`（或对应 `*cu` 资源名），调度器会按整卡显存处理并导致透传整卡，Device Plugin 会拒绝此类分配。

> `hcunum`、`hcucores` 通过 Device Plugin 的 ListAndWatch 上报；`hcumem` 因为按 MiB 计数，
> 8 卡节点的总量会超出 Device Plugin 单次上报的设备数量上限，改为由插件直接 patch 到
> Node 的 `status.capacity` / `status.allocatable`（需要 `nodes/status` 的 patch 权限）。

> **注意：** 同一节点上不要混用写了与未写 `hygon.com/hcucores` 的 Pod，两者会冲突：未写该资源时调度器默认按 `100`（独占整卡算力）处理，无法与已申请部分算力的 Pod 共享同一张物理卡。

**使用限制与 initContainers：**

- 每个 container（含 initContainer）最多申请 1 张动态 vHCU
- **支持**在 `initContainers` 中申请 vHCU；init 与业务容器按顺序分别 Allocate，plugin 会将 HAMi 稠密设备注解对齐到对应容器
- 同一物理卡上，init 阶段创建的动态 vHCU 在 init 结束后回收，再为业务容器创建（二者不会同时占用）
- `kubectl describe node` 的 Allocated 资源按 Kubernetes 规则取 `max(业务容器合计, init 容器最大值)`，**不会**把 init 与业务资源相加，这是正常行为

**部分共享示例**（申请 30% 算力、8 GB 显存）：

```yaml
apiVersion: v1
kind: Pod
metadata:
  name: hcu-dynamic-vhcu-demo
spec:
  containers:
    - name: hcu-dynamic-vhcu-demo
      image: harbor.sourcefind.cn:5443/hcu/admin/base/pytorch:2.1.0-ubuntu22.04-dtk24.04.2-py3.10
      command: [ "/bin/bash", "-c", "--" ]
      args: [ "sleep infinity & wait" ]
      resources:
        limits:
          hygon.com/hcunum: 1
          hygon.com/hcucores: 30
          hygon.com/hcumem: 8192
```

**共享算力示例**（仅申请显存，不指定算力，共享物理卡算力）：

```yaml
resources:
  limits:
    hygon.com/hcunum: 1
    hygon.com/hcumem: 8192
```

**整卡示例**（仅申请 hcunum 即默认申请 100% 算力与全部显存，不创建 vHCU，直接使用物理卡）：

```yaml
resources:
  limits:
    hygon.com/hcunum: 1
```

```bash
kubectl apply -f demo/pytorch-hcu-dynamic-vhcu.yaml
```

> 准入 Webhook 启用后会自动将 Pod 的 `schedulerName` 改写为 HCU 调度器；如未部署 Webhook，需手动设置 `spec.schedulerName: hcu-scheduler-plugin`。

**验证动态 vHCU 分配结果：**

```bash
# 查看 Pod 调度与绑定状态
kubectl get pod hcu-dynamic-vhcu-demo -o wide
kubectl describe pod hcu-dynamic-vhcu-demo | grep -E 'Annotations|hygon.com'

# 进入容器查看实际分配到的 vHCU
kubectl exec -it hcu-dynamic-vhcu-demo -- bash -c "source /opt/hygondriver/env.sh && hy-virtual -show-device-info"
```

预期输出类似：

```
Device 0:
        Actual Device: 0
        Compute units: 9
        Global memory: 8589934592 bytes
```

**Pod 退出后**，Device Plugin 会自动停止并销毁对应的动态 vHCU 实例，释放物理卡资源。

更多 Deployment / Job 等多容器示例见 [参考文档](https://developer.sourcefind.cn/document/6e17c8bc-cc32-11f1-9b14-0242ac150003?id=bbbab6ed-df5f-11f1-bddc-0242ac150003&title=2+Kubernetes%E9%9B%86%E7%BE%A4HCU%E8%99%9A%E6%8B%9F%E5%8C%96&version=66590f1e-df5f-11f1-bddc-0242ac150003) 。

## 构建

版本号由 `git describe --tags --dirty` 自动推导，无需手工维护；仓库中没有 tag 时 `build.sh` 会直接报错退出。

```bash
git tag v3.0.3          # 首次构建前需先打 tag
./build.sh              # 编译二进制、构建 Docker 镜像、导出离线 tar 包
```

构建产物（以下 `${VERSION}` 即 `git describe` 的输出，例如 `v3.0.3`）：

| 产物 | 路径 / 名称 |
|------|-------------|
| 二进制 | `k8s-device-plugin` |
| 镜像 | `harbor.sourcefind.cn:5443/hcu/admin/base/hcu-device-plugin:${VERSION}` |
| 离线包 | `hcu-device-plugin-${VERSION}.tar` |

手动编译：

```bash
export CGO_ENABLED=1
go mod tidy
go build -ldflags "-X 'main.version=$(git describe --tags --dirty)'" -o k8s-device-plugin cmd/main.go
```

> 工作区有未提交改动时 `git describe --dirty` 会带上 `-dirty` 后缀（如 `v3.0.3-dirty`），该后缀符合 Docker tag 命名规则，可直接用作镜像 tag。

> 镜像运行时通过 `LD_LIBRARY_PATH` 加载节点挂载的 `/opt/hyhal/lib`，无需在镜像内打包 HCU 底层库。

## 验证

```bash
# 查看 Device Plugin Pod 状态（mixed 模式）
kubectl get pods -n kube-system -l name=hcu-dp-ds

# HAMi 模式
kubectl get pods -n kube-system -l name=hcu-dp-ds-hami

# 查看节点 HCU 资源
kubectl describe node <node-name> | grep hygon.com

# 查看 Device Plugin 日志
kubectl logs -n kube-system -l name=hcu-dp-ds
```

## License

本项目部分代码基于 [HAMi](https://github.com/Project-HAMi/HAMi) 改编，Hygon 的修改与原创贡献均采用 [Apache License 2.0](LICENSE)。

## 第三方声明

本项目通过 Go module 引入的全部第三方开源组件，其仓库地址、固定版本、许可证类型、本地路径、版权声明及 HYGON 修改情况，
已逐项记录在 [THIRD_PARTY_NOTICES.md](THIRD_PARTY_NOTICES.md) 中，依赖清单与 [go.mod](go.mod) 保持一致。

- 所有依赖均为宽松型开源许可证（Apache-2.0 / BSD-3-Clause / BSD-2-Clause / MIT / ISC），不含 GPL、LGPL、AGPL 等 Copyleft 许可证，与本项目的 Apache License 2.0 兼容
- 除 README [License](#license) 一节声明的 HAMi 改编代码外，其余第三方组件均按上游原样引入，未做源码修改
- 依赖完整的许可证正文以各组件发行包内的 `LICENSE` / `NOTICE` 文件为准，执行 `go mod vendor` 后可在 `vendor/` 对应目录下查阅
- 新增或升级依赖（修改 `go.mod`）时，须同步更新 [THIRD_PARTY_NOTICES.md](THIRD_PARTY_NOTICES.md) 中的对应条目
