# Contributing to BillZero

Thank you for helping keep freelance invoicing free, local-first, and independent of recurring SaaS fees.

## Development Principles

1. **Zero CGo / Single Binary:** Keep `CGO_ENABLED=0` working across Windows (`amd64`), Linux (`amd64`), and macOS (`arm64`). Never introduce C library dependencies or headless browser requirements.
2. **Exact Integer-Cent Money:** Never represent currency amounts or tax math with `float32` or `float64`. Use `internal/money` (`int64` cents, basis points, and milli-units).
3. **Zero External CDNs in Web Studio:** The embedded UI (`internal/web/assets/`) must load and operate 100% offline with zero third-party requests.
4. **Minimalist Aesthetic:** Preserve the crisp light/dark neutral UI with 1px borders and clean typography. Do not add emojis, neon gradients, or decorative clutter.
5. **Security & Accounting Integrity:** Maintain OWASP CSV formula neutralization, strict JSON plugin validation, and SQLite foreign-key/WAL guarantees.

## Local Setup & Verification

```bash
# Run Go static checks and full test suite
CGO_ENABLED=0 go vet ./...
CGO_ENABLED=0 go test -v -count=1 ./...

# Validate all community plugin manifests
node scripts/validate-plugins.mjs
```

## Contributing a Community Plugin

1. Add a kebab-case JSON manifest inside `plugins/` matching `plugins/schema.json`.
2. Ensure all permissions are scoped strictly to what your hooks require.
3. Run both `node scripts/validate-plugins.mjs` and `go test ./internal/plugins/...` before opening a Pull Request.

## Pull Request Checklist

- [ ] All Go tests pass with `CGO_ENABLED=0 go test -v -count=1 ./...`
- [ ] `go vet ./...` reports zero issues
- [ ] `node scripts/validate-plugins.mjs` passes
- [ ] No hardcoded API tokens, secrets, or local machine paths
- [ ] Documentation updated if CLI flags or REST endpoints changed
