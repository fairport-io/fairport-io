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
RUN helm template seaweedfs . --namespace seaweedfs > /tmp/seaweedfs.yaml && \
    grep -q -- '-defaultReplication=001' /tmp/seaweedfs.yaml && \
    grep -q -- '-defaultReplicaPlacement=001' /tmp/seaweedfs.yaml && \
    grep -q -- '-config=/etc/sw/seaweedfs_s3_config' /tmp/seaweedfs.yaml && \
    grep -q '^provisioner: seaweedfs-csi-driver$' /tmp/seaweedfs.yaml
