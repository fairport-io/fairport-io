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

