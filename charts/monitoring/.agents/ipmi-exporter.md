# IPMI exporter

## Spec

Add Prometheus IPMI exporter to the Fairport monitoring chart. Make IPMI
metrics available to the chart's Prometheus without storing credentials in
the repository. The exporter must start on the first install before Ansible
supplies BMC targets and credentials. Later configuration must work without
a second Helm install or upgrade. Render the IPMI NetworkPolicy only when
the cluster advertises `networking.k8s.io/v1/NetworkPolicy`. Leave BMC
credentials and one `ScrapeConfig` per credential group to Ansible.

## Agent Plan

- [x] Confirm the task worktree and create this spec.
- [x] Check chart dependencies, Prometheus discovery and chart consumers.
- [x] Integrate the exporter and restrict access to the IPMI proxy to Prometheus.
- [x] Document configuration and add a render check.
- [x] Update the monitoring version and the Fairport installer pin and version.
- [x] Run chart checks and review the diff against `origin/main`.
- [x] Start with no modules or targets and preserve Ansible-managed credentials.
- [x] Verify first install, later configuration, upgrade and opt-out behavior.
- [x] Check the IPMI policy with and without the NetworkPolicy API.
- [x] Remove file discovery and verify Helm leaves scrape jobs to Ansible.

## Agent Implementation Details

Monitoring 1.1.0 enables `prometheus-ipmi-exporter` 0.9.0 by default.
Fairport 1.1.5 pins the new monitoring chart. A hook creates an empty module
map only when the Secret is missing. Ansible can update the Secret, restart
the exporter and apply a `ScrapeConfig` for each module. The monitoring
chart's Prometheus already selects these resources.

## Agent Validation

- Both charts passed `make build`, `make test` and packaged Helm lint.
- Verified the default render, ScrapeConfig CRD and selectors, disabled
  exporter, and the diff against `origin/main`.
- Installed the exporter alone on Rancher Desktop with no Secret or targets.
- Confirmed no IPMI scrape job or target volume rendered. Checked the README
  example against the bundled CRD fields and the rendered Service address.
- Verified Helm upgrade and reinstall preserved the Secret's UID and content.
- Rendered all four combinations of exporter enablement and NetworkPolicy
  API availability. Only the enabled exporter with API support emitted a policy.

The local test used no hardware collectors. No real BMC was contacted,
and the Ansible playbooks were unchanged.
