# ee/

Organisation features of KaaS Factory, under the KaaS Factory Enterprise License (`LICENSE` here),
not Apache-2.0: SSO (OIDC and SAML), SCIM users and groups, roles, a hash-chained audit log with
export, budgets, per-run agent identity and action policy.

| Package | Holds |
|---|---|
| `sso` | sign-in through the company IdP over OIDC or SAML |
| `scim` | SCIM 2.0 Users and Groups for an IdP (`factory scim`) |
| `authz` | the roles and what each may do |
| `audit` | the hash-chained audit log (`factory audit verify`, `search`, `forward`) |
| `budget` | holds money before a run and records the real cost after |
| `identity` | per-run agent tokens with no scopes |
| `policy` | decides before an action runs whether an actor may do it (`factory policy`) |

Every Go file here outside `contract/`, other than the boundary test, carries the `ee` build tag,
so the default build compiles none of it and the core builds, tests and runs without it. `notag_test.go` fails when a package
here builds without the tag.

Build and test with the tag:

```sh
go build -tags ee -o dist/factory ./cmd/factory
go test -race -tags ee ./...
```

`just test` runs both the untagged and the tagged suites. In the tagged binary, SSO, roles and audit
are compiled in and stay inert until configured. `FACTORY_POLICY` (a rules file) puts the policy
check in front of dispatch and retry, and `factory scim` needs `FACTORY_SCIM_TOKEN`.

`contract/` is the exception: the Apache-2.0 interfaces, reason codes and conformance cases that
the features here and the core both build against. It carries no build tag. See
`docs/cloud/README.md`.

Running code from here in production needs a subscription; development and testing do not.
