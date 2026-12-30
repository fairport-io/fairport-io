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
RUN helm template kubevirt . --namespace kubevirt > /dev/null
# Every image must follow kubevirt.registry, or an air-gapped mirror misses some
RUN ! helm template kubevirt . --namespace kubevirt --set kubevirt.registry=mirror.example/kubevirt | grep quay.io
RUN set -eu; chart=$(echo ./kubevirt-*.tgz); \
    render() { helm template kubevirt "$chart" --show-only templates/kubevirt.yaml "$@"; }; \
    key=fairport.ai.node-restriction.kubernetes.io/recovering; \
    render > /tmp/install; \
    test "$(grep -Fc "key: $key" /tmp/install)" = 1; \
    render --is-upgrade --set-json 'kubevirt.workloads.nodePlacement={"nodeSelector":{"pool":"vm"},"tolerations":[{"key":"dedicated","operator":"Exists"}]}' > /tmp/custom; \
    grep -Fq 'pool: vm' /tmp/custom; grep -Fq 'key: dedicated' /tmp/custom; \
    test "$(grep -Fc "key: $key" /tmp/custom)" = 1; \
    render --is-upgrade --set-json 'kubevirt.workloads.nodePlacement.tolerations=[{"key":"fairport.ai.node-restriction.kubernetes.io/recovering","operator":"Equal","value":"true","effect":"NoSchedule"}]' > /tmp/existing; \
    test "$(grep -Fc "key: $key" /tmp/existing)" = 1
