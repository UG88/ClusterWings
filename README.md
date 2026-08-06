[![Logo Image](https://cdn.pterodactyl.io/logos/new/pterodactyl_logo.png)](https://pterodactyl.io)

# Pterodactyl Wings (Kubernetes Native — ClusterWing)

Wings is Pterodactyl's server control plane, built to manage game servers. This version operates as a **100% Kubernetes-native control plane**, running game servers inside Kubernetes Pods with PersistentVolumeClaims and Services.

---

## 1. System Requirements & Dependencies

### Operating System
* **Ubuntu** (20.04, 22.04, 24.04), **Debian** (11, 12, 13), or **RHEL / Rocky / AlmaLinux** (8, 9).

### Requirements
* **Kubernetes Cluster** (v1.26+) — K3s, Minikube, Kind, MicroK8s, EKS, GKE, AKS, or bare-metal K8s.
* **kubectl** configured on the machine.
* A default **StorageClass** (e.g., `local-path`, `longhorn`, `standard`, `nfs`).
* `curl`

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

Check status:

```bash
sudo systemctl status wings
```
