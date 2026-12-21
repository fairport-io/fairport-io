# Redfish exporter

Multi-target HTTPS exporter for Prometheus. See the monitoring chart for
profiles and installation. GET /metrics checks the process. GET
/redfish?target=192.0.2.10&module=node1 scrapes one configured BMC.

Mount the chart's exporter.json at /config/exporter.json and the IPMI
exporter's YAML at /credentials/config.yml. Each scrape rereads the
selected module's user and pass. System CA validation is the default.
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

Run `make build && make test` here for the offline checks.
