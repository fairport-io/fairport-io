# Redfish exporter

Multi-target HTTPS exporter for Prometheus. See the monitoring chart for
profiles and installation. GET /metrics checks the process. GET
/redfish?target=192.0.2.10&module=node1 scrapes one configured BMC.

Mount the chart's exporter.json at /config/exporter.json and the IPMI
exporter's YAML at /credentials/config.yml. Each scrape rereads the
selected module's user and pass. System CA validation is the default.
A target fingerprint pins the exact leaf certificate before Basic auth.
Only use trusted management network addresses. Redirects are never followed.

Run `make build && make test` here for the offline checks.
