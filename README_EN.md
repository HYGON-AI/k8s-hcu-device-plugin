<!--
SPDX-License-Identifier: Apache-2.0
Copyright 2026 Hygon Information Technology Co., Ltd.
-->

# Hygon HCU Device Plugin

*[中文](README.md) | English*

The Hygon HCU Device Plugin is a Kubernetes device plugin deployed as a DaemonSet on every HCU node. It implements the [Kubernetes Device Plugin API](https://kubernetes.io/docs/concepts/extend-kubernetes/compute-storage-net/device-plugins/) to register Hygon HCU resources with the cluster so that Pods can request them.

Current version: **v3.0.3**

## Table of Contents

- [Features](#features)
- [Mode Comparison](#mode-comparison)
- [Architecture Overview](#architecture-overview)
- [Code Layout](#code-layout)
- [Prerequisites](#prerequisites)
- [Resource Registration Strategies](#resource-registration-strategies)
- [Configuration](#configuration)
- [Deployment](#deployment)
- [Usage Examples](#usage-examples)
- [Building](#building)
- [Verification](#verification)
- [License](#license)
- [Third-Party Notices](#third-party-notices)

## Features

- **Physical HCU**: discovery, registration, health checking, and whole-card allocation
- **Pre-partitioned vHCU**: registration, health checking, and scheduling of virtual HCU instances carved out in advance by an administrator
- **Dynamically partitioned vHCU (HAMi mode)**: vHCUs are created on demand at Pod startup according to the requested compute/memory, and reclaimed automatically when the Pod exits; vHCU requests are supported in both `initContainers` and app containers
- **Pre-partitioned MIG HCU**: registration, health checking, and scheduling of MIG instances
- **Configurable resource prefix**: `RESOURCE_PREFIX` (`hcu` / `*cu`) for seamless upgrades from legacy *CU clusters (resource names, HAMi annotations, and device UUIDs)
- **NUMA topology awareness**: reports each device's NUMA node to the kubelet
- **Topology registration** (HAMi mode): writes the node's HCU interconnect topology into the `kube-system/hcu-topology-info` ConfigMap

## Mode Comparison

| Mode | Strategy | Typical Resource | Pre-partitioning Required | Scheduler Required |
|------|----------|------------------|---------------------------|--------------------|
| Whole physical card | `hcu` / `mixed` | `hygon.com/hcu` | No | No |
| Pre-partitioned vHCU | `vhcu` / `mixed` | `hygon.com/hcu-share-4c-16g` | Yes (`hy-smi virtual`) | No |
| Dynamically partitioned vHCU | `hami` | `hygon.com/hcunum` + `hcucores` + `hcumem` | No | Yes ([HAMi scheduler](https://project-hami.io/zh/docs/core-concepts/scheduling), [k8s-hcu-scheduler](https://developer.sourcefind.cn/document/6e17c8bc-cc32-11f1-9b14-0242ac150003?id=bbbab6ed-df5f-11f1-bddc-0242ac150003&title=2+Kubernetes%E9%9B%86%E7%BE%A4HCU%E8%99%9A%E6%8B%9F%E5%8C%96&version=66590f1e-df5f-11f1-bddc-0242ac150003)) |
| MIG | `mig` | `hygon.com/hcu-mig-*` | Yes (`hy-smi mig`) | No |

## Architecture Overview

### Physical / Pre-partitioned Modes

```
┌───────────────────────────────────────────────────────────────┐
│                       Kubernetes Node                         │
│  ┌──────────────┐    ┌─────────────────────────────────────┐  │
│  │   Kubelet    │◄──►│ HCU Device Plugin (DaemonSet)       │  │
│  └──────────────┘    │  - ListAndWatch: report device list │  │
│                      │  - Allocate: attach devices to ctnr │  │
│                      │  - Health check (DCGM)              │  │
│                      └──────────────┬──────────────────────┘  │
│                                     │ DCGM                    │
│                      ┌──────────────▼──────────────────────┐  │
│                      │  /dev/dri  /dev/kfd  /dev/mkfd      │  │
│                      │  /etc/vdev  /etc/dmi_mig_config     │  │
│                      └─────────────────────────────────────┘  │
└───────────────────────────────────────────────────────────────┘
```

### Dynamically Partitioned vHCU (HAMi Mode)

```
  Pod (hcunum / hcucores / hcumem)
             │
             ▼
  ┌──────────────────────┐
  │  Admission Webhook   │  Rewrites schedulerName, injects
  └──────────┬───────────┘  compute/memory annotations
             ▼
  ┌──────────────────────┐
  │  HCU Scheduler       │  Selects the node and physical card,
  └──────────┬───────────┘  writes allocation annotations
             ▼
  ┌──────────────────────┐
  │  HCU Device Plugin   │  Creates the vHCU during Allocate and
  │  (strategy=hami)     │  mounts its config; destroys it on exit
  └──────────────────────┘
```

## Code Layout

```
k8s-hcu-device-plugin/
├── cmd/
│   └── main.go                          # Entry point: CLI parsing, DCGM init, per-strategy plugin startup
├── internal/pkg/
│   ├── plugin/
│   │   ├── plugin.go                    # Device plugin core: ListAndWatch / Allocate / health checks
│   │   └── register.go                  # HAMi mode: node annotation registration, Pod informer, topology ConfigMap
│   ├── util/
│   │   ├── hcu.go                       # HCU discovery, resource naming, NUMA / health checks
│   │   ├── util.go                      # HAMi scheduling annotation codec, Pod / Node patching
│   │   ├── types.go                     # Device and container data structures, constants
│   │   └── client/
│   │       └── client.go                # Kubernetes in-cluster / kubeconfig client
│   ├── log/
│   │   └── log.go                       # Single logging entry point (klog v2 wrapper, severity gating)
│   └── api/
│       └── device_register.go           # Device information API structures
├── deployment/
│   ├── static/                          # Manifests for direct kubectl apply
│   │   ├── k8s-hcu-plugin.yaml          # mixed mode (physical HCU + pre-partitioned vHCU)
│   │   ├── k8s-hcu-plugin-mig.yaml      # MIG mode
│   │   └── k8s-hcu-plugin-hami.yaml     # HAMi dynamic partitioning mode (includes RBAC)
│   └── helm/                            # Helm charts
│       ├── k8s-hcu-plugin/              # mixed mode
│       ├── k8s-hcu-plugin-mig/          # MIG mode
│       └── k8s-hcu-plugin-hami/         # HAMi mode
├── demo/                                # Example Pods
│   ├── pytorch-hcu.yaml                 # Physical HCU
│   ├── pytorch-hcu-share.yaml           # Pre-partitioned vHCU
│   ├── pytorch-hcu-mig.yaml             # MIG HCU
│   └── pytorch-hcu-dynamic-vhcu.yaml    # Dynamically partitioned vHCU
├── build.sh                             # Compile binary, build image, export offline bundle
├── Dockerfile                           # Runtime image (relies on /opt/hyhal mounted from the node)
├── go.mod / go.sum                      # Go module dependencies
├── LICENSE
├── THIRD_PARTY_NOTICES.md               # Third-party notices (version / license / copyright / modifications)
└── README.md
```

### Core Modules

| Module | Responsibility                                                                                                                                        |
|--------|-------------------------------------------------------------------------------------------------------------------------------------------------------|
| `cmd/main.go` | Parses CLI flags such as `--strategy`, initializes DCGM, and starts an independent device plugin instance per resource type according to the strategy |
| `plugin/plugin.go` | Implements the kubelet device plugin gRPC interface: `ListAndWatch` reports the device list, `Allocate` attaches devices to containers                |
| `plugin/register.go` | In HAMi mode, watches Pod events, writes device registration annotations onto the node, and maintains the `hcu-topology-info` ConfigMap               |
| `util/hcu.go` | Discovers physical cards / vHCUs / MIG instances via [hcu-dcgm](https://github.com/HYGON-AI/hcu-dcgm) and generates `hygon.com/*` resource names      |
| `util/util.go` | Annotation encoding/decoding, node locking, and Pod allocation state management shared with [k8s-hcu-scheduler](https://developer.sourcefind.cn/document/6e17c8bc-cc32-11f1-9b14-0242ac150003?id=bbbab6ed-df5f-11f1-bddc-0242ac150003&title=2+Kubernetes%E9%9B%86%E7%BE%A4HCU%E8%99%9A%E6%8B%9F%E5%8C%96&version=66590f1e-df5f-11f1-bddc-0242ac150003)                 |
| `util/client` | In-cluster Kubernetes API access (in-cluster config preferred, falls back to kubeconfig)                                                              |
| `log/log.go` | Project-wide logging entry point: wraps klog v2, implements `--log-severity` gating and bridges the settings to glog (pulled in by dpm)               |

### Runtime Dependencies

| Dependency                                                                          | Description |
|-------------------------------------------------------------------------------------|-------------|
| [hcu-dcgm](https://github.com/HYGON-AI/hcu-dcgm)                                    | Go module providing HCU device discovery, vHCU creation/destruction, and health checking |
| [Project-HAMi/HAMi](https://github.com/Project-HAMi/HAMi)                           | Node locking and scheduling coordination utilities used in HAMi mode |
| [kubevirt/device-plugin-manager](https://github.com/kubevirt/device-plugin-manager) | Device plugin lifecycle management framework |
| Node `/opt/hyhal`                                                                   | Mounted via hostPath at runtime to provide the HCU low-level libraries (not baked into the image) |

## Prerequisites

### Cluster and Nodes

| Item | Requirement |
|------|-------------|
| Kubernetes cluster | Worker nodes with HCUs installed |
| HCU driver | Driver correctly installed on the node; `/sys/class/kfd` must exist |
| hyhal | The `/opt/hyhal` directory must exist on the node and is mounted into the plugin container via hostPath |
| vHCU support | Driver version ≥ 6.2.26 (from 6.2.26 onward the virtualization command is `hy-smi virtual`) |
| Node labels | Deploying [k8s-hcu-label-node](https://developer.sourcefind.cn/document/bcbc8670-cc34-11f1-9b14-0242ac150003?id=942b80d3-df5e-11f1-bddc-0242ac150003&title=1+HCU-Lable-Node&version=942b0973-df5e-11f1-bddc-0242ac150003) is recommended to label HCU nodes automatically with `hygon.com/hcu=true` and other device labels |
| Extra requirements for dynamic vHCU | DTK ≥ 24.04, `hy-smi` ≥ v1.6.0, and a deployed [k8s-hcu-scheduler](https://developer.sourcefind.cn/document/6e17c8bc-cc32-11f1-9b14-0242ac150003?id=bbbab6ed-df5f-11f1-bddc-0242ac150003&title=2+Kubernetes%E9%9B%86%E7%BE%A4HCU%E8%99%9A%E6%8B%9F%E5%8C%96&version=66590f1e-df5f-11f1-bddc-0242ac150003) |

### Local Build

| Item | Requirement |
|------|-------------|
| Go | ≥ 1.22 (see `go.mod`) |
| CGO | Must be enabled (`CGO_ENABLED=1`) to link against the DCGM library |
| Docker | Required to build the container image |
| HCU node | Compilation works on any machine; functional verification requires a node with the driver installed |

## Resource Registration Strategies

The `--strategy` flag (or the `RESOURCE_REGISTER_STRATEGY` environment variable) controls which resource types the plugin registers:

| Strategy | Description | Example Resources |
|----------|-------------|-------------------|
| `hcu` | Register physical HCUs only | `hygon.com/hcu` |
| `vhcu` | Register pre-partitioned vHCUs only | `hygon.com/hcu-share-4c-16g` |
| `mig` | Register MIG instances only | `hygon.com/hcu-mig-4g-31gb` |
| `mixed` (default) | Register both physical HCUs and vHCUs | `hygon.com/hcu`, `hygon.com/hcu-share-*` |
| `hami` | Dynamic sharing mode | `hygon.com/hcunum` (optionally `hcucores`, `hcumem`) |

### Resource Naming (POLICY=0, default)

- **Physical HCU**: `hygon.com/hcu`
- **Pre-partitioned vHCU**: `hygon.com/hcu-share-{CUs}c-{memoryGB}g`, e.g. `hygon.com/hcu-share-4c-16g`
- **MIG**: `hygon.com/hcu-mig-{profile}`, e.g. `hygon.com/hcu-mig-4g-31gb`
- **Dynamic vHCU**: `hygon.com/hcunum`, `hygon.com/hcucores`, `hygon.com/hcumem`

`POLICY` also supports naming by device model (`1`) or by model + memory + CU count (`2`); see the configuration section below.

## Configuration

| Flag / Environment Variable | Default | Description                                                                                                    |
|-----------------------------|---------|----------------------------------------------------------------------------------------------------------------|
| `--strategy` / `RESOURCE_REGISTER_STRATEGY` | `mixed` | Resource registration strategy                                                                                 |
| `--policy` / `POLICY` | `0` | Resource naming policy: `0` default naming, `1` device model, `2` model + memory + CU                          |
| `--resource-prefix` / `RESOURCE_PREFIX` | `hcu` | Product-family prefix: `hcu` (default) or `*cu` (legacy *CU resource names / annotations / UUIDs)              |
| `--pulse` / `PULSE` | `30` | Device health check interval, in seconds                                                                       |
| `--node-name` / `NODE_NAME` | - | Name of the current node (injected via the Downward API at deploy time)                                        |
| `--topology-register` / `TOPOLOGY_REGISTER` | `true` | Whether to register the HCU topology into a ConfigMap in HAMi mode                                             |
| `--resource-multiple` / `RESOURCE_MULTIPLE` | `false` | Whether to additionally register the `hcucores` and `hcumem` resources with the kubelet in HAMi mode           |
| `--device-split-count` / `DEVICE_SPLIT_COUNT` | `4` | Maximum number of vHCUs a single physical HCU can be split into in HAMi mode (must be greater than 0)          |
| `--log-level` / `LOG_LEVEL` | `2` | Verbosity level (0-10) controlling the granularity of `V(n)` logs                                              |
| `--log-severity` / `LOG_SEVERITY` | `INFO` | Minimum severity written to stderr: `INFO` / `WARNING` / `ERROR`. Setting `WARNING` drops Info and `V(n)` logs |

> Logging is unified on klog. All output goes to stderr (never to disk) so the container runtime can collect it.

### RESOURCE_PREFIX and Legacy *CU Compatibility

| `RESOURCE_PREFIX` | Extended resources                                | HAMi device annotations | Device UUID    |
|-------------------|---------------------------------------------------|-------------------------|----------------|
| `hcu` (default)   | `hygon.com/hcu`, `hcunum` / `hcucores` / `hcumem` | `hami.io/hcu-devices-*` | `HCU-<serial>-<uniqueid>` |
| `*cu`             | `hygon.com/*cu`, `*cunum` / `*cucores` / `*cumem` | `hami.io/*cu-devices-*` | `*CU-<serial>-<uniqueid>` |

The device UUID combines the DCGM serial number (`DeviceId`) with the hardware unique ID (`UniqueId`, e.g. `0x0000000012345678`) so that cards with a duplicated or missing serial number cannot overwrite each other. If the driver or firmware does not support the hardware unique ID (query fails or returns zero), the historical serial-only `HCU-<serial>` form is used.

Set `RESOURCE_PREFIX=*cu` on both the device plugin and the scheduler when upgrading a legacy *CU cluster to preserve resource names and device UUID prefixes in existing manifests. Node labels (e.g. `hcu=on` and `hygon.com/hcu=true`) are independent of the resource prefix; keep DaemonSet affinity on the labels your cluster already uses.

**Note**: the plugin and scheduler must use the same prefix; do not mix `hcu` and `*cu` during a rolling upgrade.

### Node Label Prefix (LABEL_PREFIX) Must Match nodeAffinity and nodeSelector

This component's DaemonSets find HCU nodes through a node label — via `nodeAffinity` (mixed mode) or `nodeSelector` (MIG mode) — `hygon.com/hcu` with value `"true"` by default. Taking `nodeAffinity` as an example:

```yaml
affinity:
  nodeAffinity:
    requiredDuringSchedulingIgnoredDuringExecution:
      nodeSelectorTerms:
      - matchExpressions:
        - key: hygon.com/hcu      # must match LABEL_PREFIX of k8s-hcu-label-node
          operator: In
          values:
          - "true"
```

`k8s-hcu-label-node` decides which key to write via the `LABEL_PREFIX` environment variable (default `hygon.com/hcu`; the extra labels are `<prefix>.name`, `<prefix>.cu-count`, `<prefix>.vram`, `<prefix>.driver-version`). **If the two differ, no node carries the matching label, the DaemonSet's desired replica count becomes 0, and not a single Pod is created.** No error is reported — it just silently does nothing.

> Keep the two prefixes apart: `RESOURCE_PREFIX` only changes extended resource names (`hygon.com/hcu` resource, `hcunum`, …) and has nothing to do with node labels; node labels are controlled solely by `LABEL_PREFIX`.

**Steps to follow when changing `LABEL_PREFIX`**

1. Read the prefix label-node is actually using:

   ```bash
   kubectl -n kube-system get ds hcu-label-node -o jsonpath='{.spec.template.spec.containers[0].env[?(@.name=="LABEL_PREFIX")].value}'
   ```

2. Update every place in this project that matches that label:

   | Deployment method | Files to edit |
   |-------------------|---------------|
   | Static manifest (mixed) | the `key` inside `nodeAffinity` in `deployment/static/k8s-hcu-plugin.yaml` |
   | Static manifest (MIG) | the `nodeSelector` key in `deployment/static/k8s-hcu-plugin-mig.yaml` |
   | Static manifest (HAMi) | **No change needed**: it uses the manual label `hcu: "on"`, unaffected by `LABEL_PREFIX` |
   | Helm (mixed) | `deployment/helm/k8s-hcu-plugin/templates/daemonset.yaml` (`nodeAffinity` is hard-coded, so edit the template) |
   | Helm (MIG) | the `hygon.com/hcu` entry of `nodeSelector` in the MIG chart's `values.yaml` (leave `hcu-mode: mig` as is) |
   | Helm (HAMi) | **No change needed**: `nodeSelector` is `hcu: "on"` |

   If a cluster mixes the mixed and MIG manifests, both must be updated — otherwise only one mode's Pods will come up. HAMi nodes need the label added manually (`kubectl label node <node> hcu=on`); label-node never writes it. On such nodes label-node still sets `hygon.com/hcu=true`, and having both labels is normal.

3. Verify after re-applying:

   ```bash
   kubectl -n kube-system get ds hcu-dp-ds hcu-dp-ds-mig hcu-dp-ds-hami
   # DESIRED should equal the number of HCU nodes; 0 means the label key still does not match
   kubectl get node <node> --show-labels | tr ',' '\n' | grep hygon
   ```

**Troubleshooting: the DaemonSet exists but shows `DESIRED: 0`**

Check in this order:

- Whether the label exists on the node and its key matches the `nodeAffinity` / `nodeSelector` exactly (case, dot placement — `hygon.com/hcu`, not `hygon.com/hcu=true`);
- Whether the label-node Pod is healthy; `kubectl -n kube-system logs <label-node-pod>` prints `Label prefix: <prefix>`;
- Whether the node was filtered out by the `hcu-mode: mig` / `hcu: on` exclusion terms (the mixed manifest excludes those node types — use the matching MIG / HAMi manifest instead).

## Deployment

Manifests live under `deployment/static/` (direct `kubectl apply`) and `deployment/helm/` (Helm charts).

### 1. Install the HCU Driver

Install and load the HCU driver on the node, then confirm that `hy-smi` or `hy-smi virtual` detects the devices.

### 2. Deploy the Node Labeling Component (Recommended)

```bash
# Deploy k8s-hcu-label-node to label HCU nodes with hygon.com/hcu=true automatically
kubectl apply -f k8s-hcu-label-node.yaml
```

If label-node uses a non-default `LABEL_PREFIX`, this component's `nodeAffinity` / `nodeSelector` must use the same prefix, or the DaemonSet will create no Pods at all. See [Node Label Prefix (LABEL_PREFIX) Must Match nodeAffinity and nodeSelector](#node-label-prefix-label_prefix-must-match-nodeaffinity-and-nodeselector) above.

### 3. Physical HCU + Pre-partitioned vHCU (mixed mode, default)

Suitable for ordinary HCU nodes as well as shared nodes with pre-partitioned vHCUs. Node affinity schedules the DaemonSet onto nodes labeled `hygon.com/hcu=true` that are not dedicated to MIG or HAMi.

```bash
kubectl apply -f deployment/static/k8s-hcu-plugin.yaml
```

**Pre-partitioning vHCUs** (run on each node that should share HCUs):

1. Create vHCU instances on a physical HCU:

```bash
# Before 6.2.26
hy-virtual -d ${dev_id} \
  -create-vdevices ${num_vhcu} \
  -vdevice-compute-units $<cu_num, ...> \
  -vdevice-memory-size $<mem_size, ...>

# 6.2.26 and later
hy-smi virtual -h   # see the usage details
```

2. Label the node (optional, marks it as a shared-mode node):

```bash
kubectl label nodes <node-name> hcu-mode=share
```

3. Deploy the device plugin — mixed mode discovers and registers the vHCU resources automatically.

### 4. MIG HCU Mode

1. Create MIG instances on a physical HCU:

```bash
hy-smi mig -cgi ${gi_profile_id} -C -i ${dev_id}
# More options: hy-smi mig -h, or see the Hygon HCU Multi-Instance User Guide
```

2. Label the node:

```bash
kubectl label nodes <node-name> hcu-mode=mig
```

3. Deploy the MIG device plugin:

```bash
kubectl apply -f deployment/static/k8s-hcu-plugin-mig.yaml
```

### 5. Dynamically Partitioned vHCU (HAMi Mode)

In this mode the device plugin calls DCGM during the `Allocate` phase of container startup to create a vHCU on the fly, and destroys it once the Pod finishes — no administrator pre-partitioning required.

**Steps:**

1. Label the node:

```bash
kubectl label nodes <node-name> hcu=on
```

2. Deploy the HAMi device plugin (includes RBAC):

```bash
kubectl apply -f deployment/static/k8s-hcu-plugin-hami.yaml
```

3. [Download k8s-hcu-scheduler](https://download.sourcefind.cn:65024/5/main/Kubernetes%E6%8F%92%E4%BB%B6/dcu-scheduler) and follow the [deployment guide](https://developer.sourcefind.cn/document/6e17c8bc-cc32-11f1-9b14-0242ac150003?id=bbbab6ed-df5f-11f1-bddc-0242ac150003&title=2+Kubernetes%E9%9B%86%E7%BE%A4HCU%E8%99%9A%E6%8B%9F%E5%8C%96&version=66590f1e-df5f-11f1-bddc-0242ac150003) to install the admission webhook and custom scheduler:

```bash
kubectl apply -f cert-manager.yaml
# After installing cert-manager
kubectl apply -f vhcu-admission-webhook.yaml
kubectl apply -f vhcu-scheduler.yaml
```

4. Confirm that the node reports the resources:

```bash
kubectl describe node <node-name> | grep -E 'hcunum|hcu-register'
```

### Helm Deployment

```bash
# mixed mode (default)
helm install hcu-dp deployment/helm/k8s-hcu-plugin/

# MIG mode
helm install hcu-dp-mig deployment/helm/k8s-hcu-plugin-mig/

# HAMi mode
helm install hcu-dp-hami deployment/helm/k8s-hcu-plugin-hami/
```

> **Note**: the Helm charts and the static manifests both use image tag `v3.0.3`. If you build a different version, update `image.tag` in `values.yaml` to match.

## Usage Examples

The `demo/` directory contains example Pods for each HCU resource type; apply them directly with `kubectl apply -f demo/<file>`.

### Physical HCU (Whole Card)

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

### Pre-partitioned vHCU

An administrator must carve out the instances on the node with `hy-smi virtual` beforehand. Once the device plugin registers them under the `mixed` or `vhcu` strategy, Pods request them by profile name:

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
          hygon.com/hcu-share-4c-16g: 1   # replace with the profile name the node actually reports
```

> Each container currently supports requesting only one pre-partitioned vHCU instance.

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
          hygon.com/hcu-mig-4g-31gb: 1   # replace with the actual MIG profile
```

```bash
kubectl apply -f demo/pytorch-hcu-mig.yaml
```

### Dynamically Partitioned vHCU (HAMi Mode)

A Pod declares its HCU needs through three extended resources. The scheduler picks the physical card, and the device plugin creates the vHCU when the container starts:

| Resource (`RESOURCE_PREFIX=hcu`) | Meaning | Accepted Values |
|----------|---------|-----------------|
| `hygon.com/hcunum` | Number of HCU slots | Usually `1`; must be `1` whenever compute or memory is non-zero |
| `hygon.com/hcucores` | Share of compute | 1–100, where `100` means exclusive use of the whole card's compute |
| `hygon.com/hcumem` | Requested device memory | Measured in **MiB** (with the default `RESOURCE_MULTIPLE=false`) |

> With `RESOURCE_PREFIX=*cu`, the corresponding names are `hygon.com/*cunum`, `*cucores`, and `*cumem`.

> **Resource combinations:** Requesting only `hygon.com/hcunum` allocates the exclusive whole card; `hygon.com/hcunum` + `hygon.com/hcumem` creates a memory-only vHCU that shares the physical card's compute; requesting all three creates a vHCU with the specified compute and memory. If `hygon.com/hcucores` is requested without `hygon.com/hcumem` (or the corresponding `*cu` names), the scheduler treats the omitted memory as the whole card and would pass the physical card through, so the Device Plugin rejects such allocations.

> `hcunum` and `hcucores` are reported through the device plugin's ListAndWatch. Because `hcumem` is
> counted in MiB, the total on an 8-card node exceeds the device count a single ListAndWatch response
> can carry, so the plugin patches it directly into the node's `status.capacity` /
> `status.allocatable` instead (which requires patch permission on `nodes/status`).

> **Note:** Do not mix Pods that set `hygon.com/hcucores` with Pods that omit it on the same node—the two conflict: when omitted, the scheduler defaults to `100` (exclusive whole-card compute), which cannot share a physical card with Pods requesting only part of its compute.

**Limits and initContainers:**

- At most one dynamic vHCU per container (including init containers)
- vHCU requests in `initContainers` **are supported**; init and app containers are allocated in order, and the plugin maps dense HAMi device annotations onto the correct containers
- A dynamic vHCU created for an init container is reclaimed when that init finishes, before the app container's vHCU is created (they do not run concurrently)
- `kubectl describe node` Allocated resources follow Kubernetes rules: `max(sum of app containers, max of init containers)` — init and app requests are **not** summed; that is expected

**Partial sharing example** (30% of compute, 8 GiB of memory):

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

**Shared compute example** (memory-only request without compute, sharing the physical card's compute):

```yaml
resources:
  limits:
    hygon.com/hcunum: 1
    hygon.com/hcumem: 8192
```

**Whole-card example** (requesting `hcunum` alone defaults to 100% compute and all memory — no vHCU is created, the physical card is used directly):

```yaml
resources:
  limits:
    hygon.com/hcunum: 1
```

```bash
kubectl apply -f demo/pytorch-hcu-dynamic-vhcu.yaml
```

> Once the admission webhook is enabled it rewrites the Pod's `schedulerName` to the HCU scheduler automatically. Without the webhook you must set `spec.schedulerName: hcu-scheduler-plugin` yourself.

**Verifying the dynamic vHCU allocation:**

```bash
# Check scheduling and binding status
kubectl get pod hcu-dynamic-vhcu-demo -o wide
kubectl describe pod hcu-dynamic-vhcu-demo | grep -E 'Annotations|hygon.com'

# Inspect the vHCU actually allocated inside the container
kubectl exec -it hcu-dynamic-vhcu-demo -- bash -c "source /opt/hygondriver/env.sh && hy-virtual -show-device-info"
```

Expected output looks roughly like:

```
Device 0:
        Actual Device: 0
        Compute units: 9
        Global memory: 8589934592 bytes
```

**After the Pod exits**, the device plugin stops and destroys the corresponding dynamic vHCU instance, releasing the physical card's resources.

More multi-container examples (Deployments, Jobs, and so on) are available in the [scheduler documentation](https://developer.sourcefind.cn/document/6e17c8bc-cc32-11f1-9b14-0242ac150003?id=bbbab6ed-df5f-11f1-bddc-0242ac150003&title=2+Kubernetes%E9%9B%86%E7%BE%A4HCU%E8%99%9A%E6%8B%9F%E5%8C%96&version=66590f1e-df5f-11f1-bddc-0242ac150003).

## Building

The version is derived automatically from `git describe --tags --dirty`, so it never has to be maintained by hand. `build.sh` fails fast if the repository has no tag.

```bash
git tag v3.0.3          # create a tag before the first build
./build.sh              # compile the binary, build the Docker image, export an offline tarball
```

Build artifacts (`${VERSION}` below is the output of `git describe`, e.g. `v3.0.3`):

| Artifact | Path / Name |
|----------|-------------|
| Binary | `k8s-device-plugin` |
| Image | `harbor.sourcefind.cn:5443/hcu/admin/base/hcu-device-plugin:${VERSION}` |
| Offline bundle | `hcu-device-plugin-${VERSION}.tar` |

Manual build:

```bash
export CGO_ENABLED=1
go mod tidy
go build -ldflags "-X 'main.version=$(git describe --tags --dirty)'" -o k8s-device-plugin cmd/main.go
```

> With uncommitted changes in the working tree, `git describe --dirty` appends a `-dirty` suffix (e.g. `v3.0.3-dirty`). That suffix is a valid Docker tag, so it can be used as the image tag directly.

> At runtime the image loads `/opt/hyhal/lib` from the node through `LD_LIBRARY_PATH`, so the HCU low-level libraries do not need to be baked into the image.

## Verification

```bash
# Device plugin Pod status (mixed mode)
kubectl get pods -n kube-system -l name=hcu-dp-ds

# HAMi mode
kubectl get pods -n kube-system -l name=hcu-dp-ds-hami

# HCU resources on the node
kubectl describe node <node-name> | grep hygon.com

# Device plugin logs
kubectl logs -n kube-system -l name=hcu-dp-ds
```

## License

Parts of this project are adapted from [HAMi](https://github.com/Project-HAMi/HAMi). Hygon's modifications and original contributions are released under the [Apache License 2.0](LICENSE).

## Third-Party Notices

Every third-party open source component pulled in via Go modules — repository, pinned version, license, local path, copyright notice, and HYGON modification status — is documented item by item in [THIRD_PARTY_NOTICES.md](THIRD_PARTY_NOTICES.md), kept in sync with [go.mod](go.mod).

- All dependencies use permissive licenses (Apache-2.0 / BSD-3-Clause / BSD-2-Clause / MIT / ISC). No copyleft licenses (GPL, LGPL, AGPL) are involved, so everything is compatible with this project's Apache License 2.0.
- Apart from the HAMi-derived code noted under [License](#license), every third-party component is vendored as-is from upstream with no source modifications.
- The authoritative license text for each dependency is the `LICENSE` / `NOTICE` file shipped in its distribution; run `go mod vendor` to inspect them under `vendor/`.
- When adding or upgrading a dependency (changing `go.mod`), update the corresponding entry in [THIRD_PARTY_NOTICES.md](THIRD_PARTY_NOTICES.md).
