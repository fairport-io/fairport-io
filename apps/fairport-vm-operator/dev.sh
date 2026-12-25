#!/bin/sh
# Run inside a persistent Go builder or with a local Go toolchain.
set -eu
cd "$(dirname "$0")"
case ${1:-test} in
  test) python3 -B internal/discovery/release_test.py && go test ./... ;;
  integration)
    if [ -z "${KUBEBUILDER_ASSETS:-}" ]; then
      KUBEBUILDER_ASSETS=$(go run sigs.k8s.io/controller-runtime/tools/setup-envtest@v0.0.0-20261123162629-60736fa48f19 use -p path 1.34.1)
    fi
    test -x "$KUBEBUILDER_ASSETS/kube-apiserver"
    export KUBEBUILDER_ASSETS
    go test -count=1 -v ./internal/controller ;;
  generate)
    gen() { go run sigs.k8s.io/controller-tools/cmd/controller-gen@v0.19.0 "$@"; }
    gen object paths=./api/...
    gen crd:maxDescLen=0 paths=./api/... output:crd:dir=../../charts/fairport-vm-operator/crds ;;
  run) go run . ;;
  *) echo 'usage: ./dev.sh [test|integration|generate|run]' >&2; exit 2 ;;
esac
