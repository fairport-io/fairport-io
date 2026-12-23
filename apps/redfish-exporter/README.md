# Redfish exporter

Multi-target HTTPS exporter for Prometheus. See the monitoring chart for
profiles and installation. GET /metrics checks the process. GET
/redfish?target=192.0.2.10&module=node1 scrapes one configured BMC.

Mount the chart's exporter.json at /config/exporter.json and the IPMI
exporter's YAML at /credentials/config.yml. Overlapping requests for the same target on one
exporter share a single BMC read and HTTP response. A waiting request returns
503 if its `timeoutSeconds` expires. The next scrape rereads the selected
module's user and pass; completed responses are not cached. System CA validation is the default.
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
