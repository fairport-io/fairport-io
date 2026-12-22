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
RUN helm show chart ./*.tgz | grep -Fx "version: $VERSION" && \
    helm template openebs ./*.tgz --namespace openebs > /tmp/rendered.yaml && \
    grep -q 'name: openebs-hostpath$' /tmp/rendered.yaml && \
    grep -q 'name: local.csi.openebs.io$' /tmp/rendered.yaml && \
    ! grep -q 'name: snapshot-controller$' /tmp/rendered.yaml
