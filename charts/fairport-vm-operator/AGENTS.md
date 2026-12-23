# Fairport VM operator chart

Follow the app guidance in `../../apps/fairport-vm-operator/AGENTS.md`.
Generate CRDs from the Go API. Keep the operator opt-in in this chart
and in `../fairport`. Check both the disabled and enabled renders and
document how to protect disk keys in Kubernetes Secrets. Keep tenant rights in a
RoleBinding for each enrolled namespace.

For a release, check the image tag against the app VERSION and the
umbrella release pin against this chart's VERSION. Verify the packaged
chart and staged upgrade path. Never put site values in the public chart.
