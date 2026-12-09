# Native tracker adapters

The factory talks to three trackers natively: GitHub, Linear and Jira (Cloud and Data Center). Each
is a package under `internal/tracker/` that implements the same `api.Tracker` port, and the
`tracker` config key picks one (`github` is the default). There is no bridge protocol: a tracker
the factory supports has an adapter here.

- **One kit, no SDKs.** `internal/tracker/vendorkit` holds what Linear and Jira share: an HTTP client
  with bounded, jittered retries and the marker codec. A vendor SDK per tracker would add a
  dependency tree for a few routes each. GitHub has its own client in `internal/tracker/github`
  because it also feeds the observer and the merge queue.
- **Tokens come from the environment, never config.** Linear and Jira read the env var their
  `TokenEnv` names (`LINEAR_API_KEY`, `JIRA_API_TOKEN`) on every call; GitHub reads `GITHUB_TOKEN`
  once at start or signs as a GitHub App. A token never sits in config, an argv or a log. A failed
  Linear or Jira request names the method and path, never the query, and at most 200 bytes of the
  reply.
- **Markers survive editors that strip HTML comments.** The runner keeps state in `<!-- factory -->`
  markers; the codec adds a `factory-data:` footer line and restores them on read.
- **A footer is sealed to where it lives.** The seal is an HMAC keyed by the tracker token over the
  field and the visible text, so a footer pasted elsewhere, or written by someone without the token,
  reads as plain text.
- **Text is sanitized both ways.** Ticket text is sanitized before it reaches an agent prompt, and a
  comment goes through `sanitize.Publication` before it is posted, except the factory's own marker
  writes.
- **One port.** Each adapter's test asserts it implements `api.Tracker` and runs against a fake of
  its vendor API.

## GitLab merge requests and Azure DevOps pull requests

GitLab (`tracker: gitlab`, `GITLAB_TOKEN`, optional `GITLAB_URL`) and Azure DevOps
(`tracker: azure`, `AZURE_DEVOPS_TOKEN`, `AZURE_DEVOPS_ORG_URL`, optional `AZURE_DEVOPS_REPO`,
which defaults to the project name) also feed the observer and the merge queue, through the same
`observe.Source` and `core.MergeQueue` ports GitHub uses. A merge request iid or pull request id
stands where GitHub has a PR number. GitLab's newest pipeline is the check roll-up; on Azure it is
the newest status of each context.

Both queues are `mergeq.Pinned`. `Enqueue` pins the head SHA the request has when it is queued;
`Run` hands that SHA to the host (`sha` on GitLab's merge call, `lastMergeSourceCommit` on Azure's
completion), so the host answers 409 and the entry is refused when the head moved after approval.
The queue lives in memory: a restarted `factory run` starts it empty. `factory init` offers both
trackers.
