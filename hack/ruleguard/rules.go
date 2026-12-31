//go:build ruleguard

// Package gorules has the project's own lint rules. golangci-lint runs them with gocritic's ruleguard checker.
package gorules

import "github.com/quasilyte/go-ruleguard/dsl"

func reconcileContextInGoroutine(m dsl.Matcher) {
	m.Match(`go func($*_) { $*body }($*_)`).
		Where(m["body"].Contains(`rc.Ctx`)).
		Report(`the reconcile context is cancelled when Reconcile returns, use context.WithoutCancel with a timeout in the goroutine`)

	m.Match(`func ($_ $_) Reconcile($ctx context.Context, $_ $_) ($*_) { $*_; go func($*_) { $*body }($*_); $*_ }`).
		Where(m["body"].Contains(`$ctx`)).
		At(m["body"]).
		Report(`the reconcile context is cancelled when Reconcile returns, use context.WithoutCancel with a timeout in the goroutine`)
}

func resultWithError(m dsl.Matcher) {
	m.Match(
		`return $pkg.Result{$*_, RequeueAfter: $_, $*_}, $err`,
		`return $pkg.Result{$*_, Requeue: $_, $*_}, $err`,
	).
		Where(m["err"].Text != "nil").
		Report(`controller-runtime ignores the result when the error is not nil`)
}
