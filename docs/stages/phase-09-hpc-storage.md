# Phase 9 — HPC & Storage (Weeks 22–23)

> **AI Agent Task Brief** — Build a Slurm HPC cluster with shared Lustre storage and integrate job submission into the Atlas platform.

---

## Context

Phases 1–8 delivered a complete self-service Kubernetes platform. Phase 9 adds HPC capabilities: a Slurm cluster for batch workloads, Lustre shared storage, and a job submission API that bridges Kubernetes services with HPC compute.

## Prerequisites

- Phase 8 complete: Backstage portal operational
- GCP Compute Engine VMs available (or GKE nodes with privileged access for Slurm containers)
- Terraform modules for Compute Engine instances
- Kafka operational (for job status events)

---

## Deliverables

### 1. Slurm Cluster Infrastructure

#### [NEW] `hpc/slurm/`

**Option A: GCE VMs (recommended for production fidelity)**

Provision via Terraform:
- 1 Slurm controller node (`e2-standard-2`)
- 2 Slurm compute nodes (`e2-standard-4`)
- 1 NFS/Lustre server node (`e2-standard-2` + 200GB persistent disk)

#### [NEW] `infrastructure/terraform/modules/hpc/`

```hcl
# Controller node
resource "google_compute_instance" "slurm_controller" {
  name         = "slurm-controller"
  machine_type = var.controller_machine_type
  zone         = var.zone
  boot_disk {
    initialize_params {
      image = "ubuntu-os-cloud/ubuntu-2404-lts-amd64"
      size  = 50
    }
  }
  network_interface {
    subnetwork = var.subnet_id
    # No external IP — access via IAP tunnel
  }
  metadata = {
    enable-oslogin = "TRUE"
  }
  service_account {
    email  = var.service_account_email
    scopes = ["cloud-platform"]
  }
  tags = ["slurm-controller"]
}

# Compute nodes (count = var.compute_node_count)
resource "google_compute_instance" "slurm_compute" {
  count        = var.compute_node_count
  name         = "slurm-compute-${count.index}"
  machine_type = var.compute_machine_type
  # ... similar config
  tags = ["slurm-compute"]
}
```

**Option B: Containerized Slurm on GKE (for dev/testing)**

#### [NEW] `hpc/slurm/docker/`
Dockerfile for Slurm controller and compute images based on Ubuntu 24.04 with `slurmd`, `slurmctld`, `munge`.

### 2. Ansible Slurm Configuration

#### [NEW] `infrastructure/ansible/roles/slurm-common/`
- Install Slurm packages (from Ubuntu repo or build from source)
- Configure Munge authentication (shared key across all nodes)
- Create slurm user and group
- Configure `slurm.conf` from template

#### [NEW] `infrastructure/ansible/roles/slurm-controller/`
- Install and configure `slurmctld`
- Configure `slurmdbd` for accounting (SQLite or MySQL)
- Set up cgroup integration
- Enable systemd services

#### [NEW] `infrastructure/ansible/roles/slurm-compute/`
- Install and configure `slurmd`
- Configure cgroup resource limits
- Mount shared storage (NFS/Lustre)
- Enable systemd services

#### [NEW] `infrastructure/ansible/playbooks/slurm-cluster.yml`
```yaml
- hosts: slurm_controller
  become: true
  roles:
    - common
    - slurm-common
    - slurm-controller

- hosts: slurm_compute
  become: true
  roles:
    - common
    - slurm-common
    - slurm-compute
```

#### [NEW] `hpc/slurm/slurm.conf.j2`
```ini
ClusterName=atlas-hpc
SlurmctldHost={{ slurm_controller_hostname }}
MpiDefault=none
ProctrackType=proctrack/cgroup
ReturnToService=2
SlurmctldPidFile=/var/run/slurmctld.pid
SlurmdPidFile=/var/run/slurmd.pid
SlurmdSpoolDir=/var/spool/slurmd
SlurmUser=slurm
StateSaveLocation=/var/spool/slurmctld
TaskPlugin=task/cgroup,task/affinity
SchedulerType=sched/backfill
SelectType=select/cons_tres
AccountingStorageType=accounting_storage/slurmdbd

# Compute nodes
{% for node in slurm_compute_nodes %}
NodeName={{ node.name }} CPUs={{ node.cpus }} RealMemory={{ node.memory_mb }} State=UNKNOWN
{% endfor %}

PartitionName=batch Nodes=ALL Default=YES MaxTime=24:00:00 State=UP
PartitionName=priority Nodes=ALL MaxTime=4:00:00 State=UP PriorityTier=10
```

### 3. Shared Storage (Lustre/NFS)

#### For development: NFS

#### [NEW] `infrastructure/ansible/roles/nfs-server/`
- Install NFS server on storage node
- Export `/shared/atlas` with appropriate permissions
- Firewall rules for NFS ports

#### [NEW] `infrastructure/ansible/roles/nfs-client/`
- Mount NFS share on compute nodes at `/shared/atlas`
- Configure autofs for on-demand mounting
- Subdirectories: `/shared/atlas/jobs/`, `/shared/atlas/data/`, `/shared/atlas/results/`

#### For production: Lustre (documented architecture)

#### [NEW] `docs/architecture/lustre-architecture.md`
Document:
- MDS (Metadata Server) + MDT (Metadata Target)
- OSS (Object Storage Server) + OST (Object Storage Target)
- GCP Filestore or DDN EXAScaler Cloud as managed options
- Performance tuning: stripe count, stripe size for different workloads
- Integration with Slurm `PrologSlurmctld` for job-specific scratch directories

### 4. Job Submission Service

#### [NEW] `applications/platform-cli/`

Python CLI and API service for submitting jobs to Slurm from Kubernetes:

```text
applications/platform-cli/
├── Dockerfile
├── pyproject.toml
├── src/
│   └── platform_cli/
│       ├── __init__.py
│       ├── __main__.py       # Click CLI entry point
│       ├── config.py
│       ├── api/
│       │   ├── server.py     # FastAPI server
│       │   ├── routes.py     # Job submission endpoints
│       │   └── models.py     # Pydantic request/response models
│       ├── slurm/
│       │   ├── client.py     # SSH-based Slurm command execution
│       │   ├── templates.py  # Job script templates
│       │   └── parser.py     # Parse squeue/sacct output
│       ├── events/
│       │   └── publisher.py  # Kafka job status events
│       └── telemetry.py
└── tests/
```

**API Endpoints:**
```
POST   /api/v1/jobs              Submit a new HPC job
GET    /api/v1/jobs               List jobs (with filters: status, user, partition)
GET    /api/v1/jobs/{id}          Get job details
DELETE /api/v1/jobs/{id}          Cancel a job
GET    /api/v1/jobs/{id}/output   Get job stdout/stderr
GET    /api/v1/partitions         List Slurm partitions
GET    /api/v1/nodes              List compute nodes and status
```

**Job Submission Flow:**
```text
1. API receives job request (script, resources, partition)
2. Validate resource request against partition limits
3. Generate Slurm batch script from template
4. SSH to controller node, run `sbatch`
5. Parse job ID from sbatch output
6. Store job metadata in MySQL (job_status table)
7. Return job ID to caller
8. Background poller: periodically run `squeue`/`sacct` to update status
9. On job completion: read output from shared storage
10. Publish job status event to Kafka `job-events` topic
```

**Job Script Template:**
```bash
#!/bin/bash
#SBATCH --job-name={{ job_name }}
#SBATCH --partition={{ partition }}
#SBATCH --nodes={{ nodes }}
#SBATCH --ntasks={{ ntasks }}
#SBATCH --cpus-per-task={{ cpus_per_task }}
#SBATCH --mem={{ memory_mb }}M
#SBATCH --time={{ time_limit }}
#SBATCH --output=/shared/atlas/jobs/%j/stdout.log
#SBATCH --error=/shared/atlas/jobs/%j/stderr.log

# Setup
mkdir -p /shared/atlas/jobs/$SLURM_JOB_ID
cd /shared/atlas/jobs/$SLURM_JOB_ID

# User workload
{{ user_script }}

# Signal completion
echo "COMPLETED" > /shared/atlas/jobs/$SLURM_JOB_ID/status
```

### 5. Example HPC Workloads

#### [NEW] `hpc/jobs/examples/`

**CPU Benchmark:**
```bash
#!/bin/bash
#SBATCH --job-name=cpu-benchmark
#SBATCH --partition=batch
#SBATCH --ntasks=4
#SBATCH --cpus-per-task=2
#SBATCH --mem=4096M
#SBATCH --time=00:30:00

echo "Running CPU benchmark on $(hostname)"
echo "Allocated CPUs: $SLURM_CPUS_ON_NODE"
sysbench cpu --threads=$SLURM_CPUS_ON_NODE --time=60 run
```

**Parallel Simulation:**
```bash
#!/bin/bash
#SBATCH --job-name=monte-carlo-sim
#SBATCH --partition=batch
#SBATCH --array=1-100
#SBATCH --cpus-per-task=1
#SBATCH --mem=512M
#SBATCH --time=01:00:00

python3 /shared/atlas/data/monte_carlo.py --seed=$SLURM_ARRAY_TASK_ID \
    --output=/shared/atlas/results/sim_${SLURM_ARRAY_TASK_ID}.csv
```

### 6. Backstage Template for HPC Jobs

#### [NEW] `platform/backstage/templates/slurm-job/template.yaml`
Template that generates:
- Job script with configurable resources
- Kubernetes CronJob that triggers job submission via platform-cli API
- Monitoring dashboard for job queue metrics

### 7. HPC Monitoring

#### [NEW] `hpc/slurm/prometheus/slurm-exporter/`

Deploy or build a Slurm Prometheus exporter:
- Metrics: `slurm_queue_jobs_total` (by state: pending, running, completed, failed)
- `slurm_node_status` (by state: idle, alloc, drain, down)
- `slurm_job_wait_time_seconds` (histogram)
- `slurm_partition_utilization`

Add to Prometheus scrape config and create Grafana dashboard.

---

## Demonstrations (Required)

Document each in `docs/runbooks/hpc-operations.md`:

| Demo | Command/Action | Expected Outcome |
|---|---|---|
| Submit job | `curl -X POST /api/v1/jobs -d '{"script": "..."}'` | Job ID returned, job appears in `squeue` |
| Cancel job | `curl -X DELETE /api/v1/jobs/{id}` | Job cancelled, status updated to CANCELLED |
| Job priorities | Submit to `priority` and `batch` partitions | Priority job runs first |
| Node failure | Stop `slurmd` on compute-1 | Jobs requeued to compute-0, node marked DOWN |
| Queue monitoring | Check Grafana dashboard | Queue depth, wait time, utilization visible |
| Storage throughput | `dd if=/dev/zero of=/shared/atlas/test bs=1M count=1024` | Measure MB/s |
| Job completion event | Submit job, wait for completion | Kafka `job-events` topic receives status message |

---

## Success Criteria

1. Slurm cluster operational: `sinfo` shows all nodes in IDLE state
2. Job submission via API works end-to-end
3. Job output retrievable from shared storage
4. Job status events appear in Kafka
5. Compute node failure → jobs requeued (tested)
6. Grafana dashboard shows Slurm queue metrics
7. Backstage template generates working HPC job configuration
8. All 7 demonstrations documented with screenshots/logs

## Anti-Patterns to Avoid

- ❌ Running Slurm controller as root without dedicated slurm user
- ❌ Munge key not synchronized — causes authentication failures
- ❌ No shared storage mounted — jobs can't read input or write output
- ❌ Unbounded job time limits — set `MaxTime` per partition
- ❌ No job accounting — can't track historical usage
- ❌ SSH without key-based auth from platform-cli to controller
- ❌ Polling Slurm status too frequently — use `squeue --format` with 30s interval
