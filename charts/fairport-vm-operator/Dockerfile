FROM alpine/helm:3.20 AS build
COPY . .
ARG VERSION
RUN sed -i "s|^version: .*|version: $VERSION|g" Chart.yaml && \
    echo "./*.tgz" >> .helmignore && \
    echo "./Makefile" >> .helmignore && \
    echo "./.helmignore" >> .helmignore && \
    echo "./.dockerignore" >> .helmignore && \
    helm package .
FROM build AS test
RUN helm lint . && helm template check . --include-crds > /tmp/default && ! grep -Eq '^kind: (Deployment|DaemonSet)' /tmp/default
RUN helm template check . --set fairport-vm-operator.enabled=true > /tmp/on && grep -q '^kind: Deployment' /tmp/on
RUN helm template check ./fairport-vm-operator-*.tgz --include-crds --namespace fp-vm-system \
      --set fairport-vm-operator.enabled=true > /tmp/packaged && \
    test "$(grep -c '^kind: CustomResourceDefinition$' /tmp/packaged)" = 5 && \
    grep -q '^kind: DaemonSet$' /tmp/packaged && \
    grep -q 'automountServiceAccountToken: false' /tmp/packaged && \
    grep -q '^kind: Deployment$' /tmp/packaged && \
    ! grep -q 'SECRET_ENCRYPTION_VERIFIED' /tmp/packaged
RUN helm template check . --set fairport-vm-operator.enabled=true --set fairport-vm-operator.discovery.enabled=false > /tmp/off && ! grep -Eq 'DaemonSet|pods/log|DISCOVERY_DAEMONSET|WORKER_APPARMOR|lvmnodes|replicasets|verbs: \[patch\]' /tmp/off
RUN helm template check ./fairport-vm-operator-*.tgz --set fairport-vm-operator.enabled=true \
      --show-only templates/deployment.yaml > /tmp/controller && \
    grep -q 'preferredDuringSchedulingIgnoredDuringExecution:' /tmp/controller && \
    test "$(grep -c 'key: node-role.kubernetes.io/control-plane' /tmp/controller)" = 2 && \
    ! grep -q 'requiredDuringSchedulingIgnoredDuringExecution:' /tmp/controller
RUN set -eu; chart=$(echo ./fairport-vm-operator-*.tgz); \
    tar tzf "$chart" | grep -q '/worker/fp-virt$'; \
    test "$(grep -c '^kind: StorageClass$' /tmp/packaged)" = 1; \
    helm template check "$chart" --set fairport-vm-operator.enabled=true,fairport-vm-operator.createStorageClass=false > /tmp/external; \
    if grep -q '^kind: StorageClass$' /tmp/external; then exit 1; fi; \
    if grep -Eq '^kind: (VMProfile|VMTenant)$' /tmp/packaged; then exit 1; fi; \
    helm template check "$chart" -f example-values.yaml --set fairport-vm-operator.enabled=false > /tmp/disabled; \
    if grep -q '^kind:' /tmp/disabled; then exit 1; fi; \
    helm template check "$chart" -f example-values.yaml -n ops --set fairport-vm-operator.serviceAccount.name=custom --show-only templates/enrollment.yaml >/tmp/enrolled; \
    for kind in StorageClass VMTenant VMProfile; do test "$(grep -c "^kind: $kind$" /tmp/enrolled)" = 1; done; \
    if grep -q '^kind: RoleBinding' /tmp/enrolled; then exit 1; fi; \
    helm template check "$chart" -f example-values.yaml -n ops --set fairport-vm-operator.serviceAccount.name=custom > /tmp/tenant; \
    grep -q 'resourceNames: \["ops-check-tenant"\]' /tmp/tenant; grep -q 'serviceAccountName: custom' /tmp/tenant; \
    grep -q 'fieldPath: spec.serviceAccountName' /tmp/tenant; grep -q 'verbs: \[bind\]' /tmp/tenant; \
    for ns in ops kube-system kubevirt default; do \
      if helm template check "$chart" -n ops --set fairport-vm-operator.enabled=true --set "fairport-vm-operator.tenants.$ns.allowedProfiles[0]=small" >/dev/null 2>&1; then exit 1; fi; \
    done
RUN sh test-worker.sh
RUN set -eu; \
    grep -q 'WORKER_APPARMOR' /tmp/packaged; grep -q 'profile fp-virt' /tmp/packaged; \
    grep -Fq 'fairport.ai.node-restriction.kubernetes.io/vm-host, operator: In, values: ["true"]' /tmp/packaged; \
    grep -Fq 'resources: [lvmnodes]' /tmp/packaged; grep -Fq 'resources: [replicasets]' /tmp/packaged; \
    grep -Fq 'verbs: [list, patch]' /tmp/packaged; \
    test "$(grep -c 'group: compute.fairport.ai$' /tmp/packaged)" = 5; \
    if helm template check . --set fairport-vm-operator.enabled=true --api-versions compute.fp.ai/v1alpha1 >/tmp/legacy 2>&1; then exit 1; fi; \
    grep -q 'Legacy VM API detected' /tmp/legacy
RUN sh test-storage.sh
RUN set -eu; chart=$(echo ./fairport-vm-operator-*.tgz); \
    helm template check "$chart" --is-upgrade > /tmp/disabled-upgrade; \
    if grep -q 'pre-upgrade' /tmp/packaged /tmp/disabled-upgrade; then exit 1; fi; \
    helm template check "$chart" --is-upgrade --set fairport-vm-operator.enabled=true,fairport-vm-operator.image=example/operator:test \
      --show-only templates/crd-upgrade.yaml > /tmp/upgrade; \
    helm template check "$chart" --is-upgrade --set fairport-vm-operator.enabled=true --show-only templates/network-crd.yaml > /tmp/first-upgrade; \
    grep -Fq 'name: tenantnetworks.compute.fairport.ai' /tmp/first-upgrade; \
    grep -Fq 'helm.sh/resource-policy: keep' /tmp/first-upgrade; \
    grep -Fq 'verbs: [get, patch]' /tmp/upgrade; \
    grep -Fq 'command: ["/manager", "upgrade-crds"]' /tmp/upgrade; \
    grep -Fq 'image: "example/operator:test"' /tmp/upgrade; \
    test "$(grep -c 'pre-upgrade' /tmp/upgrade)" = 5; \
    for file in crds/*.yaml; do \
      grep -Fq "  ${file##*/}:" /tmp/upgrade; \
      grep -Fxq "      - $(sed -n 's/^  name: //p' "$file")" /tmp/upgrade; \
    done
