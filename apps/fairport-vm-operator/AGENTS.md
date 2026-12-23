# Fairport VM operator

Use the component spec in `.agents/fairport-vm-operator.md` and the repository
worktree workflow. Keep release changes on the feature branch.

## Development

- Keep the public app, examples and chart portable. Site values, keys,
  live manifests and tenant identities belong outside this repository.
- Run `./dev.sh test` and `./dev.sh integration` from this directory.
  The integration suite runs a disposable API server. It simulates the
  storage and virtualization controllers. Record hardware results separately.
- After API changes run `./dev.sh generate`. Review the generated Go and CRD
  diffs together with the examples and tests. Run `go vet ./...`.
- Use the symlinked Makefile for release builds. Run `make build && make test`
  in this app, the operator chart and the umbrella chart.

## Lifecycle safety

Preserve UID checks, the exclusive node reservation and storage finalizer.
Never replace a missing key or reformat a disk on retry. A failed wipe must
retain the backing claim, key and reservation. Test interruptions and
cross-tenant isolation before changing these paths. Keep credentials out of
logs. Run the live controller only against an explicitly selected cluster.
