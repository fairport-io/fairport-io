FROM alpine/helm:3.20 AS build
COPY . .
ARG VERSION
RUN helm dependency update && \
    sed -i "s|^version: .*|version: $VERSION|g" Chart.yaml && \
    echo "./*.tgz" >> .helmignore && \
    echo "./Makefile" >> .helmignore && \
    echo "./.helmignore" >> .helmignore && \
    echo "./.dockerignore" >> .helmignore && \
    helm package .

FROM build AS test
RUN helm template monitoring . --namespace monitoring > /tmp/default.yaml && \
    grep -Fq "config.yml: 'modules: {}'" /tmp/default.yaml && \
    grep -q 'secretName: ipmi-secret' /tmp/default.yaml && \
    ! grep -q 'ipmi-networkpolicy.yaml' /tmp/default.yaml && \
    helm template monitoring . --namespace monitoring \
      --api-versions networking.k8s.io/v1/NetworkPolicy \
      --api-versions monitoring.coreos.com/v1alpha1 > /tmp/ipmi.yaml && \
    grep -q 'ipmi-networkpolicy.yaml' /tmp/ipmi.yaml && \
    grep -Fq 'scrapeConfigSelector: {}' /tmp/ipmi.yaml && \
    ! grep -Eq 'ipmi-targets|prometheus-ipmi-exporter/templates/scrapeconfig' /tmp/ipmi.yaml && \
    helm template monitoring . --api-versions networking.k8s.io/v1/NetworkPolicy \
      --set prometheus-ipmi-exporter.enabled=false > /tmp/disabled.yaml && \
    ! grep -Eq 'prometheus-ipmi-exporter|ipmi-secret' /tmp/disabled.yaml

RUN helm template monitoring . --namespace monitoring --show-only templates/redfish-exporter.yaml \
      --api-versions networking.k8s.io/v1/NetworkPolicy \
      --set redfish-exporter.enabled=true,redfish-exporter.targets.node1.address=192.0.2.1 \
      --set prometheus-ipmi-exporter.configSecret.name=shared > /tmp/redfish.yaml && \
    grep -q 'secretName: "shared"' /tmp/redfish.yaml && \
    grep -q 'node-role.kubernetes.io/control-plane' /tmp/redfish.yaml && \
    grep -q 'kind: NetworkPolicy' /tmp/redfish.yaml && \
    grep -q 'metricsPath: /redfish' /tmp/redfish.yaml && \
    grep -q 'module: \["node1"\]' /tmp/redfish.yaml && \
    ! grep -q 'redfish-exporter' /tmp/default.yaml

RUN helm template monitoring . --set redfish-exporter.enabled=true \
      --show-only templates/redfish-dashboard.yaml > /tmp/dashboard.yaml && \
    grep -Fq '"uid":"fairport-redfish"' /tmp/dashboard.yaml && \
    test "$(wc -c < /tmp/dashboard.yaml)" -lt 4096 && \
    helm template monitoring . --set redfish-exporter.enabled=true,redfish-exporter.dashboard.enabled=false > /tmp/no-dashboard.yaml && \
    ! grep -q 'fairport-redfish' /tmp/no-dashboard.yaml

RUN helm template monitoring . --show-only templates/redfish-exporter.yaml \
      --set redfish-exporter.enabled=true,redfish-exporter.replicaCount=2 \
      --set redfish-exporter.image.repository=example.org/redfish,redfish-exporter.image.tag=test \
      --set redfish-exporter.image.pullPolicy=Always,redfish-exporter.resources.requests.cpu=50m \
      --set redfish-exporter.collectors.example.path=/redfish/v1/Example > /tmp/overrides.yaml && \
    grep -q 'replicas: 2' /tmp/overrides.yaml && \
    grep -q 'image: "example.org/redfish:test"' /tmp/overrides.yaml && \
    grep -q 'imagePullPolicy: Always' /tmp/overrides.yaml && \
    grep -q '^ *cpu: 50m' /tmp/overrides.yaml && \
    grep -q 'exporter.json:.*redfish/v1/Example' /tmp/overrides.yaml && \
    ! grep -q 'exporter.json:.*50m' /tmp/overrides.yaml

RUN helm template monitoring . --set prometheus-ipmi-exporter.enabled=false,redfish-exporter.enabled=true \
      --show-only templates/ipmi-secret.yaml --show-only templates/redfish-exporter.yaml > /tmp/redfish-only.yaml && \
    grep -q '^  name: ipmi-secret$' /tmp/redfish-only.yaml && \
    grep -Fq "config.yml: 'modules: {}'" /tmp/redfish-only.yaml && \
    grep -q 'secretName: "ipmi-secret"' /tmp/redfish-only.yaml && \
    grep -q 'key: "config.yml"' /tmp/redfish-only.yaml
