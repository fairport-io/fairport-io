# Redfish exporter

## Spec

Add a standalone Prometheus Redfish exporter and opt-in monitoring chart integration.
Reuse the IPMI module Secret. Configure resource paths, values, labels and bounded
event summaries in Helm. Support read-only BMC access without a host agent.

Overlapping requests for the same validated target in one exporter process share
one collection and its HTTP result. Other targets remain independent. Never reuse
a completed result for a new scrape.

## Agent Plan

- [x] Distinguish follower wait expiry from a leader timeout and verify cleanup and retry.
- [x] Replace busy rejections with bounded waits and verify concurrent requests, errors and retries.
- [x] Update the exporter documentation and version, then run offline checks.

- [x] Verify separate hardware and optional port scrape status.
- [x] Verify GPU sensors, slot matching and the NY1 GPU table.
- [x] Count discovered ports independently of link telemetry.
- [x] Verify per-port link status and negotiated speed with the dashboard release.
- [x] Build and test 0.1.1 for the Redfish TLS release.
- [x] Check the IPMI interface and available site telemetry.
- [x] Implement and document the component with offline checks.
- [x] Build, test and review changes against origin/main.
- [x] Detect the host manufacturer, retain overrides and verify unsupported vendor errors.
- [x] Add provisional Dell, HPE, Lenovo and Cisco profiles and test mixed-vendor discovery.
- [x] Ship opt-in TLS verification bypass and verify the release chain.

## Agent verification

0.2.0: Reproduced the overlapping 503 and the incorrect 503 for a leader
`TimeoutError` before their respective fixes. All 15 offline tests passed
with system Python. Container build and test pending CI (no local make or Docker).

Build and tests passed. Nine offline tests passed. Sampled Aivres, Supermicro and Compal over read-only Redfish. Confirmed paginated Compal inventory and first-page event summaries.

Verified discovery against Aivres, Compal and Supermicro host systems. Tested unknown vendor errors and retries offline.

Checked all seven profiles in one rendered chart with eight simulated hosts. Dell, HPE, Lenovo and Cisco are pending hardware validation.
