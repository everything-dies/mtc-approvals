# Approvals

A domain-independent satellite module for Mechanization Takes Command. Policies describe conditions and a sequence of approval stages. Publish the module independently and consume the tagged core release without workspace substitutions.

Policies are JSON-configurable: `when` contains field/operator/value conditions and `chain` contains stages with `name`, `required` and `allowedRoles`. `Resolve` selects the lowest priority, then lowest ID; `Simulate` reports each enabled policy's result and the selected chain. Comparisons support numeric values, string and boolean equality, and membership in a slice. Missing or incompatible fields do not match.

`Open` snapshots the chain and initiator with a SHA-256 hash of the JSON-encoded payload. Pass the same hash to `EvaluateVote` or `Store.RecordVote`; each voter may participate only once across a chain. A rejection closes the chain immediately. The digest uses Go's `encoding/json` representation, not a cross-language canonicalization standard; use the same encoding when reproducing hashes.

The embedded goose migrations create PostgreSQL 17 tables with forced tenant row-level security using the core migration's `public.tenant_table`. Apply core migrations first. `Store` takes a caller-managed `pgx.Tx` scoped to exactly one tenant with `SELECT set_config('app.tenant', $1, true)`; commit only if every operation succeeds, and roll back on error. Never use a superuser or bypass-RLS role for application transactions.

The core `platform.Tx` exposes document operations only, not SQL or its underlying transaction. Consequently this relational store cannot accept `env.Tx`, or share its atomic transaction, in core v0.15.0. Integration into a contract requires an upstream transaction API that exposes an appropriate relational interface; opening a separate transaction is not atomic with `env.Tx`.

Integration tests use `platform/storetest`, which starts PostgreSQL with containers or uses `STORETEST_DATABASE_URL` with a privileged test server.

The bounded two-stage quorum model is in `specs/tla/ApprovalQuorum.tla`; `model_test.go` checks its reachable states and validates document and PostgreSQL traces. PostgreSQL trace tests require `STORETEST_DATABASE_URL`.
