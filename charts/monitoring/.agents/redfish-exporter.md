# Redfish exporter

## Spec

Add a standalone Prometheus Redfish exporter and opt-in monitoring chart integration.
Reuse the IPMI module Secret. Configure resource paths, values, labels and bounded
event summaries in Helm. Support read-only BMC access without a host agent.

## Agent Plan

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

Build and tests passed. Verified opt-in rendering, shared Secret overrides, the NetworkPolicy and the packaged configuration with IPMI disabled. No deployment or installer changes.

Verified six panels and server filtering in the rendered JSON. The ConfigMap is 2,318 bytes and the chart test caps it at 4 KiB.

Verified discovery against Aivres, Compal and Supermicro host systems. Tested unknown vendor errors and retries offline.

Checked all seven profiles in one rendered chart with eight simulated hosts. Dell, HPE, Lenovo and Cisco are pending hardware validation.

Verified unchanged exporter JSON and tested pod settings and collector overrides separately.

Verified the Redfish-only render creates and mounts ipmi-secret/config.yml.
