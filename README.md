[![Logo Image](https://cdn.pterodactyl.io/logos/new/pterodactyl_logo.png)](https://pterodactyl.io)

# Pterodactyl Wings (Kubernetes Native — ClusterWing)

Wings is Pterodactyl's server control plane, built to manage game servers. This version operates as a **100% Kubernetes-native control plane**, running game servers inside Kubernetes Pods with PersistentVolumeClaims and Services.

---

## 1. Kubernetes Cluster Installation Commands

If you do not have a Kubernetes cluster running yet, choose one of the options below:

### Option A: K3s Installation (Recommended for Production & VPS)
K3s is a lightweight, production-ready Kubernetes distribution that includes a built-in `local-path` storage provisioner.

```bash
# 1. Install K3s
curl -sfL https://get.k3s.io | sh -

# 2. Configure kubeconfig permissions for root / wings
sudo mkdir -p /root/.kube
sudo cp /etc/rancher/k3s/k3s.yaml /root/.kube/config
sudo chmod 600 /root/.kube/config

# 3. Verify node and storage status
kubectl get nodes
kubectl get storageclass
```

---

### Option B: Minikube Installation (For Local Development & Testing)
```bash
# 1. Download & install Minikube
curl -LO https://storage.googleapis.com/minikube/releases/latest/minikube-linux-amd64
sudo install minikube-linux-amd64 /usr/local/bin/minikube

# 2. Start Minikube
minikube start --driver=docker

# 3. Enable local-path storage addon
minikube addons enable storage-provisioner
```

---

### Option C: Kind Installation (Kubernetes in Docker)
```bash
# 1. Download Kind
curl -Lo ./kind https://kind.sigs.k8s.io/dl/v0.20.0/kind-linux-amd64
chmod +x ./kind
sudo mv ./kind /usr/local/bin/kind

# 2. Create Kind Cluster
kind create cluster --name clusterwings
```

---

## 2. Directory & Binary Installation

Create the required configuration directory and install the Wings binary:

```bash
sudo mkdir -p /etc/pterodactyl
```

If building from source:
```bash
go build -o /usr/local/bin/wings .
sudo chmod +x /usr/local/bin/wings
```

---

## 3. Configuration (`/etc/pterodactyl/config.yml`)

Obtain your configuration block from the Pterodactyl Panel (**Admin -> Nodes -> Configuration**), save it to `/etc/pterodactyl/config.yml`, and add the `container_runtime` and `kubernetes` section:

```yaml
debug: false
container_runtime: "kubernetes"

kubernetes:
  kubeconfig: "/root/.kube/config" # Path to kubeconfig (leave blank if running inside K8s cluster)
  namespace: "pterodactyl"        # Kubernetes namespace for server pods
  storage_class: "local-path"      # StorageClass for server PVCs
  service_type: "NodePort"         # Service expose type: NodePort, ClusterIP, or LoadBalancer
  node_name: ""                    # Optional: lock pods to a specific node

uuid: "YOUR-NODE-UUID-FROM-PANEL"
token_id: "YOUR-TOKEN-ID"
token: "YOUR-SECRET-TOKEN"
remote: "https://your-panel-domain.com"

api:
  host: "0.0.0.0"
  port: 8080
  ssl:
    enabled: false
    cert: "/etc/letsencrypt/live/your-domain.com/fullchain.pem"
    key: "/etc/letsencrypt/live/your-domain.com/privkey.pem"

system:
  root_directory: "/var/lib/pterodactyl"
  log_directory: "/var/log/pterodactyl"
  data: "/var/lib/pterodactyl/volumes"
  archive_directory: "/var/lib/pterodactyl/archives"
  backup_directory: "/var/lib/pterodactyl/backups"
  username: "pterodactyl"

sftp:
  bind_address: "0.0.0.0"
  bind_port: 2022
```

---

## 4. Network & Node Allocations

1. Find the IP address of your main network interface or Kubernetes node:
   ```bash
   hostname -I | awk '{print $1}'
   ```
2. In Pterodactyl Panel (**Admin -> Nodes -> [Your Node] -> Allocation**), assign the IP address and port ranges (e.g. `25565`, `25566-25570`).
3. Each server allocation maps to a Kubernetes NodePort / Service for low-latency game traffic.

---

## 5. Starting Wings

### Test Run in Debug Mode
Confirm everything connects cleanly to the Panel and Kubernetes API:

```bash
sudo wings --debug
```

Press `CTRL+C` once verified.

---

## 6. Daemonizing with Systemd (Kubernetes Native)

Create `/etc/systemd/system/wings.service`:

```ini
[Unit]
Description=Pterodactyl Wings Daemon (Kubernetes)
After=network.target
PartOf=network.target

[Service]
User=root
WorkingDirectory=/etc/pterodactyl
LimitNOFILE=65535
PIDFile=/var/run/wings/daemon.pid
ExecStart=/usr/local/bin/wings
Restart=always
RestartSec=5s

[Install]
WantedBy=multi-user.target
```

Enable and start Wings:

```bash
sudo systemctl daemon-reload
sudo systemctl enable --now wings
```

---

## 7. Zero Data-Loss Migration Guide (Docker -> Kubernetes)

Migrating from standard Docker Wings to ClusterWings (Kubernetes) is **100% smooth with zero data loss**. Server files, worlds, player data, and configurations remain untouched.

### Step 1: Stop Existing Docker Wings Daemon
```bash
sudo systemctl stop wings
```

### Step 2: Install Kubernetes (e.g. K3s)
```bash
curl -sfL https://get.k3s.io | sh -
sudo mkdir -p /root/.kube
sudo cp /etc/rancher/k3s/k3s.yaml /root/.kube/config
```

### Step 3: Install ClusterWings Binary
Build and copy the new ClusterWings binary to `/usr/local/bin/wings`:
```bash
go build -o /usr/local/bin/wings .
```

### Step 4: Update `/etc/pterodactyl/config.yml`
Add `container_runtime: "kubernetes"` to your `/etc/pterodactyl/config.yml`.

### Step 5: Start ClusterWings Service
```bash
sudo systemctl daemon-reload
sudo systemctl start wings
```

**How it preserves data**: Server volume data resides at `/var/lib/pterodactyl/volumes/<server-uuid>`. ClusterWings automatically binds the Kubernetes PVC for each server directly to its existing volume directory. All game files, worlds, and settings are preserved without moving or re-uploading a single byte!

---

## 8. Helpful Commands & Troubleshooting Information

### Monitoring Kubernetes Resources
To view running game server Pods, PVCs, Services, and ConfigMaps created by Wings:

```bash
# View all resources in pterodactyl namespace
kubectl get all,pvc,cm -n pterodactyl

# Stream logs of a specific server Pod directly via kubectl
kubectl logs -n pterodactyl pterodactyl-<SERVER-UUID> -f

# Inspect a server Pod details or event history
kubectl describe pod -n pterodactyl pterodactyl-<SERVER-UUID>
```

### Firewall & Port Opening
Ensure the following ports are open on your host firewall (UFW, Firewalld, or Cloud Security Group):

| Port | Protocol | Purpose |
| :--- | :--- | :--- |
| `8080` | TCP | Wings HTTP API (Panel communication) |
| `2022` | TCP | Wings SFTP Server |
| `25565`+ | TCP/UDP | Game Server allocations (e.g., Minecraft, Source engine) |
| `30000-32767` | TCP/UDP | Kubernetes NodePort service range |

```bash
# UFW Example
sudo ufw allow 8080/tcp
sudo ufw allow 2022/tcp
sudo ufw allow 25565/tcp
sudo ufw allow 25565/udp
```
