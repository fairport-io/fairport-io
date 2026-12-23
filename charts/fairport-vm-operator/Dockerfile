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
    test "$(grep -c '^kind: CustomResourceDefinition$' /tmp/packaged)" = 4 && \
    grep -q '^kind: DaemonSet$' /tmp/packaged && \
    grep -q 'automountServiceAccountToken: false' /tmp/packaged && \
    grep -q '^kind: Deployment$' /tmp/packaged && \
    ! grep -q 'SECRET_ENCRYPTION_VERIFIED' /tmp/packaged
RUN helm template check . --set fairport-vm-operator.enabled=true --set fairport-vm-operator.discovery.enabled=false > /tmp/off && ! grep -Eq 'DaemonSet|pods/log|DISCOVERY_DAEMONSET' /tmp/off
RUN helm template check ./fairport-vm-operator-*.tgz --set fairport-vm-operator.enabled=true \
      --show-only templates/deployment.yaml > /tmp/controller && \
    grep -q 'preferredDuringSchedulingIgnoredDuringExecution:' /tmp/controller && \
    test "$(grep -c 'key: node-role.kubernetes.io/control-plane' /tmp/controller)" = 2 && \
    ! grep -q 'requiredDuringSchedulingIgnoredDuringExecution:' /tmp/controller
