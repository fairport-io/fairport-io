# Redfish exporter release

## Spec

Pin the monitoring release containing the optional Redfish exporter in the
Fairport installer. Keep Redfish disabled by default.

## Agent Plan
- [x] Verify Fairport 1.1.25 selects monitoring 1.2.4 with Redfish 0.3.0 by default.

- [x] Pin monitoring 1.2.3 in installer 1.1.15 and check the release chain.

- [x] Verify per-port link status and negotiated speed with the dashboard release.
- [x] Verify 1.1.9 with GPU, ConnectX and fan panels.
- [x] Build and test 1.1.8 for the Redfish TLS release.
- [x] Preserve the installer ConfigMap verbatim on upgrade and test the chart.
- [x] Update the installer pin, patch version and component list.
- [x] Build and test the installer and verify main selects all three components.
- [x] Ship opt-in TLS verification bypass and verify the release chain.

## Agent verification

Verified the 1.1.15 → 1.2.3 → 0.2.0 pins against VERSION files and unchanged
opt-in defaults using parsed YAML. Local make and Helm unavailable.

Installer build, Helm render and release enablement checks passed.
