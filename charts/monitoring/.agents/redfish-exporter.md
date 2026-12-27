# Redfish exporter

## Spec

Add a standalone Prometheus Redfish exporter and opt-in monitoring chart integration.
Reuse the IPMI module Secret. Configure resource paths, values, labels and bounded
event summaries in Helm. Support read-only BMC access without a host agent.

## Agent Plan
- [x] Verify Fairport 1.1.25 selects monitoring 1.2.4 with Redfish 0.3.0 by default.

- [x] Pin exporter 0.2.0 in monitoring 1.2.3 and verify opt-in defaults.

- [x] Verify separate hardware and optional port scrape status.
- [x] Verify GPU sensors, slot matching and the NY1 GPU table.
- [x] Keep port rows readable at full inventory size and verify the preview.
- [x] Count discovered ports independently of link telemetry.
- [x] Group hardware readings and verify the rendered dashboard stays under 4 KiB.
- [x] Verify per-port link status and negotiated speed with the dashboard release.
- [x] Verify 1.2.2 with GPU, ConnectX and fan panels.
- [x] Build and test 1.2.1 for the Redfish TLS release.
- [x] Check the IPMI interface and available site telemetry.
- [x] Implement and document the component with offline checks.
- [x] Build, test and review changes against origin/main.
- [x] Add a compact per-server Grafana dashboard and check rendering and size.
- [x] Improve collector and dashboard readability and compare rendered defaults.
- [x] Detect the host manufacturer, retain overrides and verify unsupported vendor errors.
- [x] Add provisional Dell, HPE, Lenovo and Cisco profiles and test mixed-vendor discovery.
- [x] Expose Deployment settings and separate collectors from Kubernetes resources.
- [x] Bootstrap the shared IPMI Secret for either exporter and verify Redfish alone.
- [x] Ship opt-in TLS verification bypass and verify the release chain.

## Agent verification

Verified the 1.1.15 → 1.2.3 → 0.2.0 pins against VERSION files and unchanged
opt-in defaults using parsed YAML. Local make and Helm unavailable.

Build and tests passed. Verified opt-in rendering, shared Secret overrides, the NetworkPolicy and the packaged configuration with IPMI disabled. No deployment or installer changes.

Verified eight panels and server filtering. The rendered ConfigMap is 4,094 bytes, below the 4 KiB limit. Verified five readings per GPU for 32 NY1 GPUs through Grafana. Verified 38 rows each on no1-ny1 and no5-ny1 and confirmed the full-width table loaded in Grafana.

Verified discovery against Aivres, Compal and Supermicro host systems. Tested unknown vendor errors and retries offline.

Checked all seven profiles in one rendered chart with eight simulated hosts. Dell, HPE, Lenovo and Cisco are pending hardware validation.

Verified unchanged exporter JSON and tested pod settings and collector overrides separately.

Verified the Redfish-only render creates and mounts ipmi-secret/config.yml.
