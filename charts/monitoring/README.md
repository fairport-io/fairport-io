# monitoring

Helm umbrella chart that bundles [kube-prometheus-stack](https://github.com/prometheus-community/helm-charts/tree/main/charts/kube-prometheus-stack) (Prometheus + Alertmanager + Grafana) along with VictoriaLogs and VictoriaTraces clusters for comprehensive metrics, logging, and tracing observability.

> [!NOTE]
> Metrics are enabled by default. IPMI starts with no targets. Logs and traces require additional storage.
> To enable logging and tracing, first ensure you have enough storage, then update your `values.yaml` or pass the following flags during helm installation:
> ```bash
> --set victoria-logs-cluster.enabled=true --set victoria-traces-cluster.enabled=true
> ```


> [!NOTE]
> This chart uses OpenEBS hostpath provisioners (`openebs-hostpath`) which are bundled with the Fairport Helm Chart by default for high-speed local storage but can be modified according to requirements (like using another storage class or adjusting volume size).  The adjustments can be made based on the official helm chart: [kube-prometheus-stack](https://github.com/prometheus-community/helm-charts/tree/main/charts/kube-prometheus-stack)

## kube-prometheus-stack

The industry standard for metrics collection and alert routing. It includes a Time Series Database (TSDB), service discovery, alert routing, high availability, and visualization (both Prometheus itself and Grafana).

```
+--------------------------+    +--------------------------+
| Node 1: Pod A / Node Exp |    | Node 2: Pod B / Node Exp |
+--------------------------+    +--------------------------+
             \                                /
              \______( Scrape Metrics )______/
                             |
                             v
            +----------------------------------+
            |       PROMETHEUS (HA PAIR)       |
            |  +------------+  +------------+  |
            |  |   Prom 1   |  |   Prom 2   |  |
            |  |   (TSDB)   |  |   (TSDB)   |  |
            |  +------------+  +------------+  |
            +----------------------------------+
              /              |              \
     (Alerts) /              | (Query)       \ (Remote Write)
            v                v                v
      +--------------+  +--------------+  +--------------+
      | Alertmanager |  | Grafana Pod  |  | Remote-Write |
      | (Slack / PD) |  | (Dashboards) |  | (Thanos/Ctx) |
      +--------------+  +--------------+  +--------------+
                             |
                             v
                      +--------------+
                      | Your Browser |
                      +--------------+
```

## prometheus-ipmi-exporter

The exporter starts on the first install. A Helm hook creates `ipmi-secret`
with `modules: {}` only if the Secret is missing. The Secret survives uninstall.

After installation, have Ansible update `ipmi-secret` with one
[module](https://github.com/prometheus-community/ipmi_exporter/blob/master/docs/configuration.md)
per set of read-only BMC credentials in `config.yml`. Restart the exporter
when the Secret changes because the file is mounted using `subPath`.

Ansible can then apply one `ScrapeConfig` per module. Prometheus picks up
target changes without a Helm upgrade. This example uses module `cred-1`
and the default `monitoring` release and namespace.

```yaml
apiVersion: monitoring.coreos.com/v1alpha1
kind: ScrapeConfig
metadata:
  name: ipmi-exporter-cred-1
  namespace: monitoring
spec:
  staticConfigs:
    - targets: ["192.0.2.10", "192.0.2.11"]
  metricsPath: /ipmi
  params:
    module: [cred-1]
  scrapeInterval: 1m
  scrapeTimeout: 45s
  relabelings:
    - sourceLabels: [__address__]
      targetLabel: __param_target
    - sourceLabels: [__param_target]
      targetLabel: instance
    - targetLabel: __address__
      replacement: monitoring-prometheus-ipmi-exporter.monitoring.svc:9290
```

Check `ipmi_up` in Prometheus for a value of `1` per working collector.
Helm renders the IPMI policy only when the cluster advertises
`networking.k8s.io/v1/NetworkPolicy`. When enforced, the policy allows
requests from Prometheus pods in the same namespace.
Set `prometheus-ipmi-exporter.enabled=false` to disable the exporter.

## victoria-logs-cluster

An ultra-scalable, low-resource log management and analytics solution. In this umbrella chart, it is packaged as a high-availability cluster using three distinct microservices to scale ingestion, storage, and querying independently:

- **`vlinsert`**: Ingestion microservice. Receives log streams, parses them, and distributes them to storage nodes. Formatted to run with 2 replicas and hard pod anti-affinity.
- **`vlstorage`**: Storage backend. Stores the log data securely with standard OpenEBS hostpath persistent volumes (10Gi requested per replica) and compressed column-oriented storage. Handles retention limits (2 hours by default).
- **`vlselect`**: Query engine. Fetches logs from storage nodes and computes aggregations for dashboards.
- **Vector Agent**: Bundled as a local logging daemonset. It runs on every Kubernetes node, auto-discovers and tails pod log files, structures the logs into JSON, and stream-forwards them to `vlinsert`.

```
+--------------------------+    +--------------------------+
| Node 1: Pods (App Logs)  |    | Node 2: Pods (App Logs)  |
+--------------------------+    +--------------------------+
             |                                |
   (Read stdout/stderr)             (Read stdout/stderr)
             v                                v
+--------------------------+    +--------------------------+
| Vector DaemonSet Pod 1   |    | Vector DaemonSet Pod 2   |
+--------------------------+    +--------------------------+
             \                                /
              \______( Forward Logs )________/
                             |
                             v
            +----------------------------------+
            |      vlinsert (HA INGEST)        |
            |  +------------+  +------------+  |
            |  | vlinsert 1 |  | vlinsert 2 |  |
            |  +------------+  +------------+  |
            +----------------------------------+
                             |
                   (Store Compressed Logs)
                             v
            +----------------------------------+
            |      vlstorage (HA STORAGE)      |
            |  +------------+  +------------+  |
            |  |vlstorage 1 |  |vlstorage 2 |  |
            |  +------------+  +------------+  |
            +----------------------------------+
                             ^
                   (Read Logs for Query)
                             |
            +----------------------------------+
            |       vlselect (HA QUERY)        |
            |  +------------+  +------------+  |
            |  | vlselect 1 |  | vlselect 2 |  |
            |  +------------+  +------------+  |
            +----------------------------------+
                             |
                    (LogQL/Query API)
                             v
                      +--------------+
                      | Grafana Pod  |
                      | (Dashboards) |
                      +--------------+
                             |
                             v
                      +--------------+
                      | Your Browser |
                      +--------------+
```

## victoria-traces-cluster

A distributed tracing backend designed for high ingestion performance, low storage overhead, and Jaeger-compatible query support. Like VictoriaLogs, it decouples trace processing into a microservice-based cluster:

- **`vtinsert`**: Ingestion endpoint. Receives traces from application instrumentation (e.g., OpenTelemetry SDKs, Jaeger/Zipkin clients) over standard protocols and streams them to the storage nodes. Formatted to run with 2 replicas and hard pod anti-affinity.
- **`vtstorage`**: Storage backend. Stores structured trace spans in highly compressed columnar formats using OpenEBS hostpath volumes (10Gi requested per replica).
- **`vtselect`**: Query engine. Provides a standard Jaeger-compatible Query API so Grafana or Jaeger UI can seamlessly query and visualize transaction timelines and service dependency graphs.

```
+----------------------------------------------------------+
|                  APPLICATIONS / PODS                     |
|  (OpenTelemetry SDKs, Jaeger Client, Zipkin Client, etc) |
+----------------------------------------------------------+
             \                                /
              \______( Push Traces )_________/
                             |
                             v
            +----------------------------------+
            |      vtinsert (HA INGEST)        |
            |  +------------+  +------------+  |
            |  | vtinsert 1 |  | vtinsert 2 |  |
            |  +------------+  +------------+  |
            +----------------------------------+
                             |
                   (Store Structured Spans)
                             v
            +----------------------------------+
            |      vtstorage (HA STORAGE)      |
            |  +------------+  +------------+  |
            |  |vtstorage 1 |  |vtstorage 2 |  |
            |  +------------+  +------------+  |
            +----------------------------------+
                             ^
                   (Read Traces for Query)
                             |
            +----------------------------------+
            |       vtselect (HA QUERY)        |
            |  +------------+  +------------+  |
            |  | vtselect 1 |  | vtselect 2 |  |
            |  +------------+  +------------+  |
            +----------------------------------+
                             |
                     (Jaeger Query API)
                             v
                      +--------------+
                      | Grafana Pod  |
                      | (Dashboards) |
                      +--------------+
                             |
                             v
                      +--------------+
                      | Your Browser |
                      +--------------+
```


## Redfish exporter

The **Redfish hardware** Grafana dashboard shows one server at a time.
The Scrape complete panel reports hardware and optional port reads separately.
The GPU table joins processor model, health and state with core and memory
temperatures, BMC Tlimit readings, PCIe lanes and GPU power by GPU name.
The table queries one minute behind to allow the five-minute scrape to finish.
The Aivres power path adds one read per GPU. Remove its entry from
`collectors.gpu.powerPaths` to omit that read. Missing readings stay empty.
GPU counts use GPU processor names. ConnectX counts use PCIe model names or
MCX7 and MCX8 part numbers. Missing inventory stays blank. Fan RPM readings
identify chassis sensors and may include front and rear readings per fan.
Inventory counts discovered ports even when link status is unavailable.
Each port shows its negotiated speed when available, otherwise its link state.
The label includes the model, adapter ID and port. Up and Down require
an explicit Redfish status. No data covers null, unrecognized or unreadable
port data. An adapter without advertised ports has no rows. Set
`redfish-exporter.collectors.network.ports: false` to skip the extra reads.
Power falls back to the BMC average when instantaneous readings are missing.
Critical entries include historical events on the fetched pages. Set
`redfish-exporter.dashboard.enabled=false` to omit the dashboard.

Enable this independently of IPMI. Install the Prometheus Operator ScrapeConfig
CRD and allow the exporter to reach the management network on TCP 443.
Use a separate release per site when management addresses overlap.

```yaml
redfish-exporter:
  enabled: true
  targets:
    node1:
      address: 192.0.2.10
      # profile: aivres  # optional override
      # module: shared-readonly  # defaults to node1
      # fingerprint: <64 lowercase hex digits from a trusted source>
  resources:
    requests:
      cpu: 50m
  collectors:
    memory:
      enabled: true
    idl:
      maxPages: 2
```

Use `collectors` for Redfish queries and `resources` for container requests
and limits. The Deployment reads `image.repository`, `image.tag`,
`image.pullPolicy`, `replicaCount`, `affinity` and `tolerations` from the same
section. By default one replica prefers control-plane nodes.

Prometheus scrapes cached metrics. Each exporter replica polls all configured
BMCs independently. Keep one replica to avoid duplicate polling. See the
[exporter polling intervals](../../apps/redfish-exporter/README.md).

The chart creates a ScrapeConfig per target. Both exporters share
`prometheus-ipmi-exporter.configSecret` (Secret `ipmi-secret`, key `config.yml`).
When either exporter is enabled, the Helm hook creates an empty module map
only if the Secret is missing. Ansible supplies the credentials. Redfish rereads
the mounted module's user and pass on every poll. Keep credentials out of
values. For self-signed certificates, set the trusted SHA-256 fingerprint
of the DER leaf and update it on certificate rotation. Alternatively, set
`redfish-exporter.tls.insecureSkipVerify: true` for a trusted management network.
Unpinned targets then use encrypted HTTPS without server authentication.
An impersonating server could receive the read-only credentials. Explicit
fingerprints are always checked.

The Redfish target `node1` uses `modules.node1` by default. Ansible writes
the shared `config.yml` to the `ipmi-secret` Secret. Redfish reads only
`user` and `pass` from this example.

```yaml
modules:
  node1:
    user: fpreadonly
    pass: "<per-host-password>"
    driver: LAN_2_0
    privilege: user
    timeout: 20000
    collectors: [ipmi, chassis, bmc]
```

Leave profile unset for automatic detection. The first poll reads the host
system Manufacturer, skipping NVIDIA baseboards. The exporter caches a successful
match until restart. Restart it after replacing a server at the same address.
Unknown vendors produce an error log and zero for
both redfish_up and redfish_scrape_complete. Discovery retries on the next poll.

Aivres, Compal and Supermicro have been tested on hardware. Initial Dell iDRAC,
HPE iLO, Lenovo XClarity and Cisco UCS C-Series profiles use documented paths
and synthetic tests. Check redfish_resource_up on each firmware version.
Profiles can coexist in the same release. Set aliases for alternate manufacturer
strings. Cisco discovers its system ID per host, even with a profile override.

See values.yaml for every path, array, property, label and enum. Set a collector's
paths.<profile> to override its default path for one vendor. Scope a collector
with profiles or disable it with enabled: false. Use /* to follow collection
member links and children to read member subresources. Use arrays for inline
sensors. Labels should contain only stable hardware identifiers. Never select
log messages, timestamps, serial numbers or IDs from event entries as labels.

- redfish_up indicates a successful resource read in the latest fresh health poll.
  Check redfish_last_success_timestamp_seconds by group for freshness and
  Prometheus up for exporter availability.
- redfish_resource_up reports request and traversal success for a configured
  path. redfish_scrape_complete tracks the hardware scrape, including adapter inventory.
  Optional port discovery and reads have their own redfish_port_scrape_complete
  metric. It is 0 on failure, 1 on success and absent when skipped. A missing
  field or unmapped enum produces no reading. Health maps OK to 1, Warning to
  0 and Critical to -1. PCIe X16 and Gen6 become 16 and 6.
- redfish_resource exposes numeric values by server, path and property.
  redfish_member_info indicates inventory presence. Compare expected slots
  only after a successful traversal. BMC inventory may reflect the last POST.
- redfish_events counts entries by severity on the fetched pages.
  redfish_event_latest_timestamp_seconds tracks the latest dated entry.
  These are historical entries, including resolved events. By default logs
  read one page. redfish_events_partial flags incomplete history. Inventory
  allows eight pages and maxMembers per collection. Increase maxPages per
  resource only after checking BMC load and scrape time.

Example queries for the current inventory and fan speed readings:

```promql
redfish_resource{property="Members@odata.count",path=~".*/PCIeDevices"}
redfish_resource{array="Fans",property="Reading",units="RPM"}
redfish_events{severity="Critical"}
```
