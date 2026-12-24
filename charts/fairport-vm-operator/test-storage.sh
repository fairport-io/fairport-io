#!/bin/sh
set -eu

# Offline Helm has no API server. Substitute only the lookup in a disposable chart.
dir=$(mktemp -d)
tar xzf ./fairport-vm-operator-*.tgz -C "$dir"
cd "$dir/fairport-vm-operator"
render() {
    helm template check . -n ops --set fairport-vm-operator.enabled=true "$@"
}
render --show-only templates/enrollment.yaml > ../class.yaml
sed -i 's/lookup "storage.k8s.io\/v1" "StorageClass" "" "fp-vm-lvm"/.Values.fixture/' templates/enrollment.yaml
{
    echo 'fixture:'
    sed '/^---/d; s/^/  /' ../class.yaml
} > ../existing.yaml
render -f ../existing.yaml > ../external
! grep -q '^kind: StorageClass$' ../external || exit 1
cat > ../owner.yaml <<'YAML'
fixture:
  metadata:
    labels:
      app.kubernetes.io/managed-by: Helm
    annotations:
      meta.helm.sh/release-name: check
      meta.helm.sh/release-namespace: ops
YAML
render -f ../existing.yaml -f ../owner.yaml > ../owned
grep -q '^kind: StorageClass$' ../owned
sed -i 's/namespace: ops/namespace: other/' ../owner.yaml
render -f ../existing.yaml -f ../owner.yaml > ../other
! grep -q '^kind: StorageClass$' ../other || exit 1
if render -f ../existing.yaml --set fixture.parameters.volgroup=wrong > ../invalid 2>&1; then exit 1; fi
grep -q 'Incompatible fp-vm-lvm' ../invalid
