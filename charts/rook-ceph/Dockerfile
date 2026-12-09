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
RUN helm template rook-ceph . --namespace rook-ceph > /tmp/rook-ceph.yaml && \
    [ "$(grep -c 'fairport.io/rook-ceph: "true"' /tmp/rook-ceph.yaml)" -eq 2 ]
