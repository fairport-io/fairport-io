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
