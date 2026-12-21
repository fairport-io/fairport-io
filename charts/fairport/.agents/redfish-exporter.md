# Redfish exporter release

## Spec

Pin the monitoring release containing the optional Redfish exporter in the
Fairport installer. Keep Redfish disabled by default.

## Agent Plan

- [x] Preserve the installer ConfigMap verbatim on upgrade and test the chart.
- [x] Update the installer pin, patch version and component list.
- [x] Build and test the installer and verify main selects all three components.
- [x] Ship opt-in TLS verification bypass and verify the release chain.

## Agent verification

Installer build, Helm render and release enablement checks passed.
