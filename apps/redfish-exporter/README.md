# Redfish exporter

Multi-target HTTPS exporter for Prometheus. See the monitoring chart for
profiles and installation. GET /metrics checks the process. GET
/redfish?target=192.0.2.10&module=node1 returns cached metrics for one configured BMC.

Mount the chart's exporter.json at /config/exporter.json and the IPMI
exporter's YAML at /credentials/config.yml. Each worker rereads credentials
on each polling cycle. Prometheus requests never trigger BMC traffic.

| Collector | Target interval |
| --- | --- |
| System, chassis, power, thermal and other sensors | 30 seconds |
| GPU health and power | 1 minute |
| Network adapters, ports and event logs | 5 minutes |
| PCIe devices, slots, CPUs, memory and storage | 30 minutes |

Run one exporter replica. Within a process, workers stagger startup by up to
30 seconds and serialize access per configured address. Each cycle shares
one connection and a `timeoutSeconds` budget with a 29-second socket timeout
cap. Slow reads can delay the next cycle. Failed health connections back off
from 60 seconds to 5 minutes. Optional collectors retry on their normal cadence.

`redfish_last_success_timestamp_seconds{server,group}` records the last fully
successful collection per group (0 before first success). Each poll replaces
its group's samples, including on failure. Samples expire after two polling
intervals. `redfish_up` is 0 during warmup, after a failed health connection
or when health expires. A partial health read can still indicate reachability.
`redfish_scrape_complete` requires fresh, complete hardware collections.

System CA validation is the default.
A target fingerprint pins the exact leaf certificate before Basic auth.
Setting `tls.insecureSkipVerify` to true skips server verification for unpinned
targets and can expose credentials to impersonation. It defaults to false.
Only use trusted management network addresses. Redirects are never followed.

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

`redfish_gpu_reading` groups numeric readings by GPU name, model, health,
state and reading type. Temperature sensor names and PCIe slots must match
the processor name. The optional profile-specific `powerPaths` template
uses `{gpu}` for that name. Unavailable core temperatures are NaN.

With `ports: true` on the network collector, the exporter follows Aivres
`Oem.Public.NetworkPorts` links or standard `Ports` and `NetworkPorts`
collections after the other hardware reads. The scrape deadline and a shared
`maxMembers` port limit bound the extra requests.

- `redfish_port_count` counts discovered ports per server before link reads.
- `redfish_port_link_up` reports 1 for up, 0 for down and -1 for unknown.
- `redfish_port_speed_mbps` reports negotiated Mbps only for up ports with a speed.

Link and speed use server, adapter, port and optional model labels. When port collection
runs, `redfish_port_scrape_complete` is 1 on success and 0 for discovery or
read errors, including a deadline reached during port collection. A missing
link status is unknown and still counts as a successful read. Adapter inventory
and other hardware failures still affect `redfish_scrape_complete`.

Run `make build && make test` here for the offline checks.
