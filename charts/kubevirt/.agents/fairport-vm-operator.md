# VM worker recovery

Allow virt-handler to advertise devices while the VM operator waits for a recovering worker.

## Agent Plan
Preserve customer placement settings, include the recovery toleration once and test packaged installs and upgrades.

Packaged install and upgrade tests passed for custom selectors, tolerations and an existing recovery rule. Verified the disabled render and implicit Equal. Moving the rule into the chart preserved both test configurations byte for byte.
