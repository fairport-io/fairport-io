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
RUN helm template rook-ceph-cluster . --namespace rook-ceph > /tmp/rook-ceph-cluster.yaml && \
    grep -q 'encryptedDevice: "true"' /tmp/rook-ceph-cluster.yaml && \
    grep -A1 '^ *encryption:$' /tmp/rook-ceph-cluster.yaml | grep -q 'enabled: true' && \
    [ "$(grep -c 'key: fairport.io/rook-ceph$' /tmp/rook-ceph-cluster.yaml)" -eq 3 ] && \
    [ "$(grep -c 'allowMultiplePerNode: false' /tmp/rook-ceph-cluster.yaml)" -eq 2 ] && \
    grep -q 'instances: 2' /tmp/rook-ceph-cluster.yaml && \
    grep -q 'app: rook-ceph-rgw' /tmp/rook-ceph-cluster.yaml && \
    ! grep -q 'kind: CephFilesystem' /tmp/rook-ceph-cluster.yaml
